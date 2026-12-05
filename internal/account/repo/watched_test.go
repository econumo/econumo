package repo_test

import (
	"context"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestAccountRepo_ListWatched(t *testing.T) {
	repo, _, f := newAccountRepo(t)
	seedUser(t, f, userA, "A")
	seedUser(t, f, userB, "B")
	seedAccount(t, f, acctCash, userA, "Cash")
	seedAccount(t, f, acctBank, userA, "Bank")
	f.Account(fixture.Account{ID: "aaaa1111-0000-0000-0000-0000000000a3", UserID: userA, Name: "Gone", Deleted: true})
	hiddenAcct := f.Account(fixture.Account{UserID: userA, Name: "Stash"})
	seedAccount(t, f, acctOther, userB, "Shared")
	f.AccountAccess(acctOther, userA, 1)

	visible := f.Folder(fixture.Folder{UserID: userA, Name: "Main"})
	hidden := f.Folder(fixture.Folder{UserID: userA, Name: "Hidden", Hidden: true})
	f.AccountInFolder(visible, acctCash)
	f.AccountInFolder(hidden, hiddenAcct)
	// B's hidden folder holding A's account does not hide it from A.
	bHidden := f.Folder(fixture.Folder{UserID: userB, Name: "B hidden", Hidden: true})
	f.AccountInFolder(bHidden, acctBank)

	got, err := repo.ListWatched(context.Background(), vo.MustParseId(userA))
	if err != nil {
		t.Fatalf("ListWatched: %v", err)
	}
	var names []string
	for _, a := range got {
		names = append(names, a.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"Bank", "Cash"}) {
		t.Fatalf("watched = %v, want Cash and Bank", names)
	}
}

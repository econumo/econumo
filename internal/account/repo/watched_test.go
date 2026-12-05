package repo_test

import (
	"context"
	"slices"
	"testing"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func watchedNames(t *testing.T, repo *accountrepo.Repo, userID string) []string {
	t.Helper()
	got, err := repo.ListWatched(context.Background(), vo.MustParseId(userID))
	if err != nil {
		t.Fatalf("ListWatched: %v", err)
	}
	var names []string
	for _, a := range got {
		names = append(names, a.Name)
	}
	slices.Sort(names)
	return names
}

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

	if names := watchedNames(t, repo, userA); !slices.Equal(names, []string{"Bank", "Cash", "Shared"}) {
		t.Fatalf("watched = %v, want Bank, Cash and the shared account A may write to", names)
	}
}

// TestAccountRepo_ListWatchedSharedAccess pins the SQL to the transaction
// feature's write-access rule: the owner, or an ACCEPTED admin/user grant.
func TestAccountRepo_ListWatchedSharedAccess(t *testing.T) {
	cases := []struct {
		label    string
		role     int
		accepted bool
		want     bool
	}{
		{"admin", 0, true, true},
		{"user", 1, true, true},
		{"guest", 2, true, false},
		{"pending admin", 0, false, false},
		{"pending user", 1, false, false},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			repo, _, f := newAccountRepo(t)
			seedUser(t, f, userA, "A")
			seedUser(t, f, userB, "B")
			seedAccount(t, f, acctOther, userB, "Shared")
			if c.accepted {
				f.AccountAccess(acctOther, userA, c.role)
			} else {
				f.AccountAccessPending(acctOther, userA, c.role)
			}
			got := slices.Equal(watchedNames(t, repo, userA), []string{"Shared"})
			if got != c.want {
				t.Fatalf("watched = %v, want %v", got, c.want)
			}
		})
	}

	t.Run("member's hidden folder hides it only from the member", func(t *testing.T) {
		repo, _, f := newAccountRepo(t)
		seedUser(t, f, userA, "A")
		seedUser(t, f, userB, "B")
		seedAccount(t, f, acctOther, userB, "Shared")
		f.AccountAccess(acctOther, userA, 1)
		hidden := f.Folder(fixture.Folder{UserID: userA, Name: "Hidden", Hidden: true})
		f.AccountInFolder(hidden, acctOther)
		if names := watchedNames(t, repo, userA); len(names) != 0 {
			t.Fatalf("member watched = %v, want none", names)
		}
		if names := watchedNames(t, repo, userB); !slices.Equal(names, []string{"Shared"}) {
			t.Fatalf("owner watched = %v, want Shared", names)
		}
	})

	t.Run("deleted shared account", func(t *testing.T) {
		repo, _, f := newAccountRepo(t)
		seedUser(t, f, userA, "A")
		seedUser(t, f, userB, "B")
		gone := f.Account(fixture.Account{UserID: userB, Name: "Gone", Deleted: true})
		f.AccountAccess(gone, userA, 0)
		if names := watchedNames(t, repo, userA); len(names) != 0 {
			t.Fatalf("watched = %v, want none", names)
		}
	})
}

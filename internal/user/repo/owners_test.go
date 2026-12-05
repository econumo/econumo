package repo_test

import (
	"context"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestUserRepo_ListActiveIDsOwningAccounts(t *testing.T) {
	repo, _, db := newRepos(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA})
	f.User(fixture.User{ID: userB, Inactive: true})
	f.User(fixture.User{ID: userC})
	f.User(fixture.User{ID: "44444444-4444-4444-4444-444444444444"})
	onlyDeleted := f.User(fixture.User{ID: "55555555-5555-5555-5555-555555555555"})
	f.Account(fixture.Account{UserID: userA})
	f.Account(fixture.Account{UserID: userA})
	f.Account(fixture.Account{UserID: userB})
	f.Account(fixture.Account{UserID: userC})
	f.Account(fixture.Account{UserID: onlyDeleted, Deleted: true})

	got, err := repo.ListActiveIDsOwningAccounts(context.Background())
	if err != nil {
		t.Fatalf("ListActiveIDsOwningAccounts: %v", err)
	}
	want := []vo.Id{vo.MustParseId(userA), vo.MustParseId(userC)}
	if !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
}

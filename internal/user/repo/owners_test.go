package repo_test

import (
	"context"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestUserRepo_ListActiveIDsWithWritableAccounts(t *testing.T) {
	repo, _, db := newRepos(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA})
	f.User(fixture.User{ID: userB, Inactive: true})
	f.User(fixture.User{ID: userC})
	f.User(fixture.User{ID: "44444444-4444-4444-4444-444444444444"})
	onlyDeleted := f.User(fixture.User{ID: "55555555-5555-5555-5555-555555555555"})
	writer := f.User(fixture.User{ID: "66666666-6666-6666-6666-666666666666"})
	guest := f.User(fixture.User{ID: "77777777-7777-7777-7777-777777777777"})
	pending := f.User(fixture.User{ID: "88888888-8888-8888-8888-888888888888"})
	deletedShare := f.User(fixture.User{ID: "99999999-9999-9999-9999-999999999999"})
	f.Account(fixture.Account{UserID: userA})
	f.Account(fixture.Account{UserID: userA})
	f.Account(fixture.Account{UserID: userB})
	shared := f.Account(fixture.Account{UserID: userC})
	gone := f.Account(fixture.Account{UserID: onlyDeleted, Deleted: true})
	f.AccountAccess(shared, writer, 1)
	f.AccountAccess(shared, guest, 2)
	f.AccountAccessPending(shared, pending, 0)
	f.AccountAccess(gone, deletedShare, 0)

	got, err := repo.ListActiveIDsWithWritableAccounts(context.Background())
	if err != nil {
		t.Fatalf("ListActiveIDsWithWritableAccounts: %v", err)
	}
	want := []vo.Id{vo.MustParseId(userA), vo.MustParseId(userC), vo.MustParseId(writer)}
	if !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
}

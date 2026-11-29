package server_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	categoryrepo "github.com/econumo/econumo/internal/category/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestOnboardingIconUsage(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	me := f.User(fixture.User{Name: "Me"})
	other := f.User(fixture.User{Name: "Other", Email: "other@example.test"})
	f.Category(fixture.Category{UserID: me, Icon: "home"})
	f.Category(fixture.Category{UserID: me, Icon: "home", Type: 1})
	f.Category(fixture.Category{UserID: me, Icon: "pets", Archived: true})
	f.Category(fixture.Category{UserID: other, Icon: "cake"})
	f.Account(fixture.Account{UserID: me, Icon: "savings"})
	f.Account(fixture.Account{UserID: me, Icon: "wallet"})
	f.Account(fixture.Account{UserID: me, Icon: "paid", Deleted: true})
	f.Connect(me, other)
	shared := f.Account(fixture.Account{UserID: other, Icon: "credit_card"})
	f.AccountAccess(shared, me, 1)

	u := server.NewOnboardingIconUsage(categoryrepo.NewRepo(db.Engine, db.TX), accountrepo.NewRepo(db.Engine, db.TX))
	for kind, want := range map[string]string{model.SuggestIconCategory: "home,home", model.SuggestIconAccount: "savings,wallet"} {
		got, err := u.UsedIcons(context.Background(), vo.MustParseId(me), kind)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		if strings.Join(got, ",") != want {
			t.Fatalf("%s icons = %v, want %s", kind, got, want)
		}
	}
	if got, err := u.UsedIcons(context.Background(), vo.MustParseId(me), "envelope"); err == nil {
		t.Fatalf("unknown kind = %v", got)
	}
}

package server_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	categoryrepo "github.com/econumo/econumo/internal/category/repo"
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

	u := server.NewOnboardingIconUsage(categoryrepo.NewRepo(db.Engine, db.TX))
	got, err := u.UsedIcons(context.Background(), vo.MustParseId(me))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if strings.Join(got, ",") != "home,home" {
		t.Fatalf("category icons = %v", got)
	}
}

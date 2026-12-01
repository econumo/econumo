package account_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

type createdAccount struct{ owner, id vo.Id }

type recordingAccountIcons struct{ got []createdAccount }

func (r *recordingAccountIcons) AccountCreated(_ context.Context, ownerID, id vo.Id) {
	r.got = append(r.got, createdAccount{ownerID, id})
}

func TestCreateAccount_ReportsOnlyThePlaceholder(t *testing.T) {
	db := dbtest.New(t)
	svc := newAccessSvc(t, db)
	f := fixture.New(t, db)
	owner := f.User(fixture.User{Name: "Owner"})
	folder := f.Folder(fixture.Folder{UserID: owner, Name: "Main"})
	rec := &recordingAccountIcons{}
	svc.SetCreatedIcons(rec)
	var ids []string
	for _, icon := range []string{model.PlaceholderIcon, "credit_card"} {
		res, err := svc.CreateAccount(context.Background(), vo.MustParseId(owner), model.CreateAccountRequest{
			Id: vo.NewId().String(), Name: "Acct " + icon, CurrencyId: fixture.USD, FolderId: folder, Balance: vo.NewFlexString("0"), Icon: icon,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Item.Id)
	}
	if len(rec.got) != 1 || rec.got[0] != (createdAccount{vo.MustParseId(owner), vo.MustParseId(ids[0])}) {
		t.Fatalf("reported %+v, want only %s", rec.got, ids[0])
	}
}

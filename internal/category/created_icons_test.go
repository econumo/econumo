package category_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
)

type createdCategory struct{ owner, id vo.Id }

type recordingCategoryIcons struct{ got []createdCategory }

func (r *recordingCategoryIcons) CategoryCreated(_ context.Context, ownerID, id vo.Id) {
	r.got = append(r.got, createdCategory{ownerID, id})
}

func TestCreateCategory_ReportsOnlyThePlaceholder(t *testing.T) {
	db := dbtest.New(t)
	svc, _, owner := newGuardCategorySvc(t, db, &fakeDebtUsage{})
	rec := &recordingCategoryIcons{}
	svc.SetCreatedIcons(rec)
	ctx := context.Background()
	picked := "shopping_cart"
	given := model.PlaceholderIcon
	var ids []string
	for _, icon := range []*string{nil, &given, &picked} {
		res, err := svc.CreateCategory(ctx, vo.MustParseId(owner), model.CreateCategoryRequest{Id: vo.NewId().String(), Name: "Cat " + vo.NewId().String()[:8], Type: "expense", Icon: icon})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Item.Id)
	}
	if len(rec.got) != 2 || rec.got[0] != (createdCategory{vo.MustParseId(owner), vo.MustParseId(ids[0])}) || rec.got[1].id != vo.MustParseId(ids[1]) {
		t.Fatalf("reported %+v, want the first two of %v", rec.got, ids)
	}
}

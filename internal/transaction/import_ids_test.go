package transaction

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type stubImportIDLists struct {
	stubImportLabelOwner
	categories, payees []model.ImportNamed
	createdCategories  []string
}

func (s *stubImportIDLists) CategoriesByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error) {
	return s.categories, nil
}

func (s *stubImportIDLists) PayeesByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error) {
	return s.payees, nil
}

func (s *stubImportIDLists) CreateCategory(ctx context.Context, ownerID vo.Id, name string, income bool) (model.ImportNamed, error) {
	s.createdCategories = append(s.createdCategories, name)
	return model.ImportNamed{ID: vo.NewId().String(), Name: name, OwnerID: ownerID.String(), Income: income}, nil
}

func importWithIDs(t *testing.T, imp *stubImportIDLists, user vo.Id, csv string, m model.ImportMapping) (*model.ImportResult, []*model.Transaction) {
	t.Helper()
	var saved []*model.Transaction
	svc := &Service{importer: &savingImporter{stubImportIDLists: imp, saved: &saved}, repo: &stubImportRepo{}, tx: passthroughTx{}, clock: fixedClock{now: time.Now()}}
	acct := imp.account.ID
	date := "2024-03-01"
	res, err := svc.ImportTransactionList(context.Background(), user, model.ImportRequest{
		File: []byte(csv), Mapping: m, AccountId: &acct, Date: &date,
	})
	if err != nil {
		t.Fatalf("ImportTransactionList: %v", err)
	}
	return res, saved
}

type savingImporter struct {
	*stubImportIDLists
	saved *[]*model.Transaction
}

func (s *savingImporter) SaveTransaction(ctx context.Context, tr *model.Transaction) error {
	*s.saved = append(*s.saved, tr)
	return nil
}

func newIDListsStub(user vo.Id) *stubImportIDLists {
	return &stubImportIDLists{stubImportLabelOwner: stubImportLabelOwner{
		account:       &model.ImportAccount{ID: vo.NewId().String(), Name: "Checking", OwnerID: user.String()},
		labelsByOwner: map[string][]model.ImportNamed{},
		tagsByOwner:   map[string][]model.ImportNamed{},
		nextLabelID:   vo.NewId(),
	}}
}

func TestImportIDColumns(t *testing.T) {
	user := vo.NewId()
	food1, food2 := vo.NewId().String(), vo.NewId().String()
	salary := vo.NewId().String()
	archived := vo.NewId().String()
	foreignPayee := vo.NewId().String()
	ownPayee := vo.NewId().String()
	l1, l2 := vo.NewId().String(), vo.NewId().String()

	mk := func() *stubImportIDLists {
		imp := newIDListsStub(user)
		imp.categories = []model.ImportNamed{
			{ID: food1, Name: "Food", OwnerID: user.String()},
			{ID: food2, Name: "Food", OwnerID: user.String()},
			{ID: salary, Name: "Salary", OwnerID: user.String(), Income: true},
			{ID: archived, Name: "Old", OwnerID: user.String(), Archived: true},
		}
		imp.payees = []model.ImportNamed{{ID: ownPayee, Name: "Shop", OwnerID: user.String()}}
		imp.labelsByOwner[user.String()] = []model.ImportNamed{
			{ID: l1, Name: "A", OwnerID: user.String()}, {ID: l2, Name: "B", OwnerID: user.String()},
		}
		return imp
	}
	m := model.ImportMapping{Amount: "Amount", CategoryID: "CatId", PayeeID: "PayeeId", LabelIDs: "LabelIds", Category: "Cat"}

	t.Run("the second of two same-named categories is used", func(t *testing.T) {
		res, saved := importWithIDs(t, mk(), user, "Amount,CatId\n-10,"+food2+"\n", m)
		if res.Imported != 1 || saved[0].CategoryID == nil || saved[0].CategoryID.String() != food2 {
			t.Fatalf("res=%+v category=%v, want %s", res, saved[0].CategoryID, food2)
		}
	})
	t.Run("an archived category is used like the name path does", func(t *testing.T) {
		_, saved := importWithIDs(t, mk(), user, "Amount,CatId\n-10,"+archived+"\n", m)
		if saved[0].CategoryID == nil || saved[0].CategoryID.String() != archived {
			t.Fatalf("category=%v, want %s", saved[0].CategoryID, archived)
		}
	})
	t.Run("an unknown (deleted) category id leaves the field empty and imports the row", func(t *testing.T) {
		imp := mk()
		res, saved := importWithIDs(t, imp, user, "Amount,CatId,Cat\n-10,"+vo.NewId().String()+",Food\n", m)
		if res.Imported != 1 || res.Skipped != 0 || saved[0].CategoryID != nil {
			t.Fatalf("res=%+v category=%v, want imported with no category", res, saved[0].CategoryID)
		}
		if len(imp.createdCategories) != 0 {
			t.Fatalf("created %v, an unresolved id must not fall back to the name", imp.createdCategories)
		}
	})
	t.Run("an income category id on an expense row leaves the field empty", func(t *testing.T) {
		res, saved := importWithIDs(t, mk(), user, "Amount,CatId\n-10,"+salary+"\n10,"+salary+"\n", m)
		if res.Imported != 2 {
			t.Fatalf("res=%+v", res)
		}
		// rows are saved bottom-up
		if saved[1].CategoryID != nil {
			t.Fatalf("expense row category = %v, want none", saved[1].CategoryID)
		}
		if saved[0].CategoryID == nil || saved[0].CategoryID.String() != salary {
			t.Fatalf("income row category = %v, want %s", saved[0].CategoryID, salary)
		}
	})
	t.Run("another user's payee id leaves the field empty", func(t *testing.T) {
		res, saved := importWithIDs(t, mk(), user, "Amount,PayeeId\n-10,"+foreignPayee+"\n-5,"+ownPayee+"\n", m)
		if res.Imported != 2 || saved[1].PayeeID != nil || saved[0].PayeeID == nil || saved[0].PayeeID.String() != ownPayee {
			t.Fatalf("res=%+v saved=%v %v", res, saved[1].PayeeID, saved[0].PayeeID)
		}
	})
	t.Run("labelIds with two ids attach both, skipping unknown ones", func(t *testing.T) {
		_, saved := importWithIDs(t, mk(), user, "Amount,LabelIds\n-10,\""+l1+", "+l2+","+vo.NewId().String()+"\"\n", m)
		if len(saved[0].LabelIDs) != 2 || saved[0].LabelIDs[0].String() != l1 || saved[0].LabelIDs[1].String() != l2 {
			t.Fatalf("labels = %v", saved[0].LabelIDs)
		}
	})
	t.Run("a name column still find-or-creates", func(t *testing.T) {
		imp := mk()
		_, saved := importWithIDs(t, imp, user, "Amount,Cat\n-10,Brand New\n", m)
		if len(imp.createdCategories) != 1 || saved[0].CategoryID == nil {
			t.Fatalf("created=%v category=%v", imp.createdCategories, saved[0].CategoryID)
		}
	})
	t.Run("a blank id cell falls back to the name column", func(t *testing.T) {
		_, saved := importWithIDs(t, mk(), user, "Amount,CatId,Cat\n-10,,Salary\n10,,Salary\n", m)
		if saved[0].CategoryID == nil {
			t.Fatalf("income row should find Salary by name")
		}
	})
	t.Run("a tag id attaches the tag", func(t *testing.T) {
		imp := mk()
		tag := vo.NewId().String()
		imp.tagsByOwner[user.String()] = []model.ImportNamed{{ID: tag, Name: "Trip", OwnerID: user.String()}}
		_, saved := importWithIDs(t, imp, user, "Amount,TagId\n-10,"+tag+"\n", model.ImportMapping{Amount: "Amount", TagID: "TagId"})
		if saved[0].TagID == nil || saved[0].TagID.String() != tag {
			t.Fatalf("tag = %v, want %s", saved[0].TagID, tag)
		}
	})
	t.Run("more label ids than a transaction holds fail the row", func(t *testing.T) {
		ids := make([]string, maxTransactionLabels+1)
		for i := range ids {
			ids[i] = vo.NewId().String()
		}
		res, saved := importWithIDs(t, mk(), user, "Amount,LabelIds\n-10,\""+strings.Join(ids, ",")+"\"\n-5,"+l1+"\n", m)
		if res.Imported != 1 || len(saved) != 1 || len(saved[0].LabelIDs) != 1 {
			t.Fatalf("res=%+v saved=%d, want only the second row", res, len(saved))
		}
	})
	t.Run("an id wins over a populated name cell", func(t *testing.T) {
		imp := mk()
		withNames := model.ImportMapping{Amount: "Amount", CategoryID: "CatId", Category: "Cat", PayeeID: "PayeeId", Payee: "Payee"}
		_, saved := importWithIDs(t, imp, user, "Amount,CatId,Cat,PayeeId,Payee\n-10,"+food2+",Brand New,"+ownPayee+",Other Shop\n", withNames)
		if saved[0].CategoryID == nil || saved[0].CategoryID.String() != food2 || saved[0].PayeeID == nil || saved[0].PayeeID.String() != ownPayee {
			t.Fatalf("category=%v payee=%v", saved[0].CategoryID, saved[0].PayeeID)
		}
		if len(imp.createdCategories) != 0 {
			t.Fatalf("created %v from the name cell", imp.createdCategories)
		}
	})
}

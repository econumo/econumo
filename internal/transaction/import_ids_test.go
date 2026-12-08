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

type idAccountImporter struct {
	*savingImporter
	accounts map[string]*model.ImportAccount
}

func (s *idAccountImporter) AccountByID(ctx context.Context, userID vo.Id, id vo.Id) (*model.ImportAccount, error) {
	return s.accounts[id.String()], nil
}

func importWithAccounts(t *testing.T, imp *stubImportIDLists, accounts map[string]*model.ImportAccount, user vo.Id, csv string, m model.ImportMapping, override string) (*model.ImportResult, []*model.Transaction) {
	t.Helper()
	var saved []*model.Transaction
	importer := &idAccountImporter{savingImporter: &savingImporter{stubImportIDLists: imp, saved: &saved}, accounts: accounts}
	svc := &Service{importer: importer, repo: &stubImportRepo{}, tx: passthroughTx{}, clock: fixedClock{now: time.Now()}}
	date := "2024-03-01"
	req := model.ImportRequest{File: []byte(csv), Mapping: m, Date: &date}
	if override != "" {
		req.AccountId = &override
	}
	res, err := svc.ImportTransactionList(context.Background(), user, req)
	if err != nil {
		t.Fatalf("ImportTransactionList: %v", err)
	}
	return res, saved
}

func TestImport_AccountIdColumn(t *testing.T) {
	user := vo.NewId()
	imp := newIDListsStub(user)
	other := &model.ImportAccount{ID: vo.NewId().String(), Name: "Other", OwnerID: user.String()}
	accounts := map[string]*model.ImportAccount{imp.account.ID: imp.account, other.ID: other}
	m := model.ImportMapping{Amount: "Amount", AccountID: "AcctId"}

	t.Run("the id cell wins over the override and a blank cell keeps it", func(t *testing.T) {
		res, saved := importWithAccounts(t, imp, accounts, user, "Amount,AcctId\n-10,"+strings.ToUpper(other.ID)+"\n-5,\n", m, imp.account.ID)
		if res.Imported != 2 || res.Skipped != 0 {
			t.Fatalf("res=%+v", res)
		}
		// rows are saved bottom-up
		if saved[1].AccountID.String() != other.ID || saved[0].AccountID.String() != imp.account.ID {
			t.Fatalf("accounts = %s, %s; want %s then %s", saved[1].AccountID, saved[0].AccountID, other.ID, imp.account.ID)
		}
	})
	t.Run("an id cell alone is enough, no account mapping or override", func(t *testing.T) {
		res, saved := importWithAccounts(t, imp, accounts, user, "Amount,AcctId\n-10,"+other.ID+"\n", m, "")
		if res.Imported != 1 || saved[0].AccountID.String() != other.ID {
			t.Fatalf("res=%+v saved=%v", res, saved)
		}
	})
}

func TestImport_AccountIdColumnInvalidFailsRow(t *testing.T) {
	user := vo.NewId()
	imp := newIDListsStub(user)
	accounts := map[string]*model.ImportAccount{imp.account.ID: imp.account}
	m := model.ImportMapping{Amount: "Amount", AccountID: "AcctId"}
	// the unwritable, deleted and unknown ids all come back nil from AccountByID
	// (the production lookup refuses both), none falls back to the override
	csv := "Amount,AcctId\n-10," + vo.NewId().String() + "\n-5," + imp.account.ID + "\n-7,not-an-id\n"
	res, saved := importWithAccounts(t, imp, accounts, user, csv, m, imp.account.ID)
	if res.Imported != 1 || res.Skipped != 2 || len(saved) != 1 {
		t.Fatalf("res=%+v saved=%d", res, len(saved))
	}
	if rows := res.Errors["Account not found for provided accountId"]; len(rows) != 2 || rows[0] != 2 || rows[1] != 4 {
		t.Fatalf("errors=%v", res.Errors)
	}
}

func TestImport_StaleAccountOverrideFailsOnlyRowsWithoutAnId(t *testing.T) {
	user := vo.NewId()
	imp := newIDListsStub(user)
	accounts := map[string]*model.ImportAccount{imp.account.ID: imp.account}
	m := model.ImportMapping{Amount: "Amount", AccountID: "AcctId"}
	res, saved := importWithAccounts(t, imp, accounts, user, "Amount,AcctId\n-10,"+imp.account.ID+"\n-5,\n", m, vo.NewId().String())
	if res.Imported != 1 || res.Skipped != 1 || len(saved) != 1 || saved[0].AccountID.String() != imp.account.ID {
		t.Fatalf("res=%+v saved=%d", res, len(saved))
	}
	if rows := res.Errors["Account not found for provided accountId"]; len(rows) != 1 || rows[0] != 3 {
		t.Fatalf("errors=%v", res.Errors)
	}
}

func TestImport_StaleAccountOverrideWithoutIdColumnStillAborts(t *testing.T) {
	user := vo.NewId()
	imp := newIDListsStub(user)
	res, saved := importWithAccounts(t, imp, map[string]*model.ImportAccount{}, user, "Amount\n-10\n", model.ImportMapping{Amount: "Amount"}, vo.NewId().String())
	if res.Imported != 0 || len(saved) != 0 || !hasKey(res.Errors, "Account not found for provided accountId") {
		t.Fatalf("res=%+v", res)
	}
}

func TestImport_LabelIdsAndNamesAreMerged(t *testing.T) {
	user := vo.NewId()
	l1, l2 := vo.NewId().String(), vo.NewId().String()
	mk := func() *stubImportIDLists {
		imp := newIDListsStub(user)
		imp.labelsByOwner[user.String()] = []model.ImportNamed{
			{ID: l1, Name: "A", OwnerID: user.String()}, {ID: l2, Name: "B", OwnerID: user.String()},
		}
		return imp
	}
	m := model.ImportMapping{Amount: "Amount", LabelIDs: "LabelIds", Labels: "Labels"}

	t.Run("a file label is kept and an existing one added, repeats collapse", func(t *testing.T) {
		imp := mk()
		fresh := vo.NewId()
		imp.nextLabelID = fresh
		_, saved := importWithIDs(t, imp, user, "Amount,LabelIds,Labels\n-10,\""+l1+","+l2+"\",Fresh;A\n", m)
		got := saved[0].LabelIDs
		if len(got) != 3 || got[0].String() != l1 || got[1].String() != l2 || got[2].String() != fresh.String() {
			t.Fatalf("labels = %v, want [%s %s %s]", got, l1, l2, fresh)
		}
	})
	t.Run("both cells blank clear the labels", func(t *testing.T) {
		_, saved := importWithIDs(t, mk(), user, "Amount,LabelIds,Labels\n-10,,\n", m)
		if len(saved[0].LabelIDs) != 0 {
			t.Fatalf("labels = %v", saved[0].LabelIDs)
		}
	})
	t.Run("ids alone are unchanged when the names cell is blank", func(t *testing.T) {
		_, saved := importWithIDs(t, mk(), user, "Amount,LabelIds,Labels\n-10,"+l2+",\n", m)
		if len(saved[0].LabelIDs) != 1 || saved[0].LabelIDs[0].String() != l2 {
			t.Fatalf("labels = %v", saved[0].LabelIDs)
		}
	})
}

func hasKey(m map[string][]int, k string) bool { _, ok := m[k]; return ok }

package imports_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const runID = "0b000000-0000-0000-0000-000000000001"

func classifyRows(t *testing.T, h *harness, caller string, account *string, rows ...model.ClassifyRowInput) (*model.ClassifyRowsResult, error) {
	t.Helper()
	return h.svc.ClassifyRows(context.Background(), vo.MustParseId(caller), model.ClassifyRowsRequest{AccountID: account, RunID: runID, Rows: rows})
}

func strp(s string) *string { return &s }

type vocab struct{ coffee, refunds, payee, tag, label string }

func seedVocab(h *harness, owner string) vocab {
	uid := vo.MustParseId(owner)
	v := vocab{
		coffee:  h.f.Category(fixture.Category{UserID: owner, Name: "Coffee"}),
		refunds: h.f.Category(fixture.Category{UserID: owner, Name: "Refunds", Type: 1}),
		payee:   h.f.Payee(fixture.Payee{UserID: owner, Name: "Blue Bottle"}),
		tag:     h.f.Tag(fixture.Tag{UserID: owner, Name: "Treat"}),
		label:   h.f.Label(fixture.Label{UserID: owner, Name: "Work"}),
	}
	h.entities.add(h.entities.categories, uid, v.coffee, "Coffee")
	h.entities.categories[uid] = append(h.entities.categories[uid], model.ImportNamed{ID: v.refunds, Name: "Refunds", OwnerID: owner, Income: true})
	h.entities.add(h.entities.payees, uid, v.payee, "Blue Bottle")
	h.entities.add(h.entities.tags, uid, v.tag, "Treat")
	h.entities.add(h.entities.labels, uid, v.label, "Work")
	return v
}

func TestClassify_RulesOnly(t *testing.T) {
	h := setup(t)
	v := seedVocab(h, userA)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "description", MatchValue: "blue bottle", CategoryID: v.coffee, PayeeID: v.payee, TagID: v.tag, LabelIDs: []string{v.label}})
	res, err := classifyRows(t, h, userA, nil,
		model.ClassifyRowInput{Key: "0", Type: "expense", Text: "BLUE BOTTLE #12"},
		model.ClassifyRowInput{Key: "1", Type: "expense", Text: "Hardware store"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.CanCreate || res.AISkipped != "off" || res.AICapped != 0 || len(res.Rows) != 2 {
		t.Fatalf("result = %+v", res)
	}
	r := res.Rows[0]
	if r.Key != "0" || r.Skip || r.Category == nil || r.Payee == nil || r.Tag == nil || len(r.Labels) != 1 {
		t.Fatalf("row 0 = %+v", r)
	}
	if *r.Category.ID != v.coffee || r.Category.Name != "Coffee" || r.Category.By != "rule" || r.Category.IsNew {
		t.Errorf("category = %+v", r.Category)
	}
	if *r.Payee.ID != v.payee || r.Payee.Name != "Blue Bottle" || r.Payee.By != "rule" {
		t.Errorf("payee = %+v", r.Payee)
	}
	if r.Tag.ID != v.tag || r.Tag.Name != "Treat" || r.Labels[0].ID != v.label || r.Labels[0].Name != "Work" {
		t.Errorf("tag/labels = %+v %+v", r.Tag, r.Labels)
	}
	if e := res.Rows[1]; e.Category != nil || e.Payee != nil || e.Tag != nil || e.Skip || len(e.Labels) != 0 {
		t.Errorf("row 1 = %+v", e)
	}
}

func TestClassify_SkipRuleFirst(t *testing.T) {
	h := setup(t)
	v := seedVocab(h, userA)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "description", MatchValue: "bottle", CategoryID: v.coffee})
	skip := h.f.ImportRule(fixture.ImportRule{UserID: userA, Action: "skip", MatchField: "description", MatchValue: "bottle", Priority: 9})
	res, err := classifyRows(t, h, userA, nil, model.ClassifyRowInput{Key: "0", Type: "expense", Text: "Blue Bottle"})
	if err != nil {
		t.Fatal(err)
	}
	r := res.Rows[0]
	if !r.Skip || r.SkipRuleID == nil || *r.SkipRuleID != skip || r.Category != nil {
		t.Fatalf("row = %+v", r)
	}
}

func TestClassify_SourceScopedRuleIgnored(t *testing.T) {
	h := setup(t)
	v := seedVocab(h, userA)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, SourceID: source, MatchField: "description", MatchValue: "bottle", CategoryID: v.coffee})
	h.f.ImportRule(fixture.ImportRule{UserID: userA, Action: "skip", SourceID: source, MatchField: "description", MatchValue: "bottle"})
	res, err := classifyRows(t, h, userA, nil, model.ClassifyRowInput{Key: "0", Type: "expense", Text: "Blue Bottle"})
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Rows[0]; r.Skip || r.Category != nil {
		t.Fatalf("row = %+v", r)
	}
}

func TestClassify_RuleCategoryTypeMismatch(t *testing.T) {
	h := setup(t)
	v := seedVocab(h, userA)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "description", MatchValue: "bottle", CategoryID: v.coffee, PayeeID: v.payee})
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "description", MatchValue: "bottle", CategoryID: v.refunds, Priority: 1})
	res, err := classifyRows(t, h, userA, nil,
		model.ClassifyRowInput{Key: "0", Type: "expense", Text: "Blue Bottle"},
		model.ClassifyRowInput{Key: "1", Type: "income", Text: "Blue Bottle"})
	if err != nil {
		t.Fatal(err)
	}
	if c := res.Rows[0].Category; c == nil || *c.ID != v.coffee {
		t.Errorf("expense row category = %+v", c)
	}
	in := res.Rows[1]
	if in.Category == nil || *in.Category.ID != v.refunds || in.Payee == nil {
		t.Errorf("income row = %+v", in)
	}
}

func TestClassify_PayeeFieldRule(t *testing.T) {
	h := setup(t)
	v := seedVocab(h, userA)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "external_payee", MatchType: "exact", MatchValue: "BB Coffee", CategoryID: v.coffee})
	res, err := classifyRows(t, h, userA, nil,
		model.ClassifyRowInput{Key: "0", Type: "expense", Text: "card purchase", Payee: strp("BB Coffee")},
		model.ClassifyRowInput{Key: "1", Type: "expense", Text: "BB Coffee", Payee: strp("Other")},
		model.ClassifyRowInput{Key: "2", Type: "expense", Text: "BB Coffee"})
	if err != nil {
		t.Fatal(err)
	}
	got := []bool{res.Rows[0].Category != nil, res.Rows[1].Category != nil, res.Rows[2].Category != nil}
	if got[0] != true || got[1] != false || got[2] != true {
		t.Fatalf("matches = %v", got)
	}
}

func TestClassify_SharedAccountUsesOwnerRules(t *testing.T) {
	h := setup(t)
	vA := seedVocab(h, userA)
	vB := seedVocab(h, userB)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "description", MatchValue: "bottle", CategoryID: vA.coffee})
	h.f.ImportRule(fixture.ImportRule{UserID: userB, MatchField: "description", MatchValue: "bottle", CategoryID: vB.coffee})
	h.accounts.shared = true
	row := model.ClassifyRowInput{Key: "0", Type: "expense", Text: "Blue Bottle"}
	res, err := classifyRows(t, h, userA, strp(acctB), row)
	if err != nil {
		t.Fatal(err)
	}
	if c := res.Rows[0].Category; c == nil || *c.ID != vB.coffee {
		t.Fatalf("category = %+v, want the owner's %s", c, vB.coffee)
	}
	if res.CanCreate {
		t.Error("a user-role member must not create entities in the owner's lists")
	}
	h.accounts.sharedAdmin = true
	if res, err = classifyRows(t, h, userA, strp(acctB), row); err != nil || !res.CanCreate {
		t.Errorf("admin: CanCreate = %v, %v", res != nil && res.CanCreate, err)
	}
	if res, err = classifyRows(t, h, userA, strp(acct1), row); err != nil || !res.CanCreate || *res.Rows[0].Category.ID != vA.coffee {
		t.Errorf("own account: %+v, %v", res, err)
	}
}

func TestClassify_DeletedAccount(t *testing.T) {
	h := setup(t)
	h.accounts.deleted = true
	_, err := classifyRows(t, h, userA, strp(acct1), model.ClassifyRowInput{Key: "0", Type: "expense", Text: "x"})
	var ve *errs.ValidationError
	if !errors.As(err, &ve) || ve.MsgCode != errs.CodeTransactionAccountDeleted {
		t.Fatalf("err = %v", err)
	}
}

func TestClassify_NoWriteAccess(t *testing.T) {
	h := setup(t)
	row := model.ClassifyRowInput{Key: "0", Type: "expense", Text: "x"}
	if _, err := classifyRows(t, h, userA, strp(acctB), row); !isNotFound(err) {
		t.Fatalf("foreign account: %v", err)
	}
	if _, err := classifyRows(t, h, userA, strp(vo.NewId().String()), row); !isNotFound(err) {
		t.Fatalf("unknown account: %v", err)
	}
}

func TestClassifyRowsRequest_Validate(t *testing.T) {
	ok := model.ClassifyRowInput{Key: "0", Type: "expense", Text: "x"}
	req := func(rows ...model.ClassifyRowInput) model.ClassifyRowsRequest {
		return model.ClassifyRowsRequest{RunID: runID, Rows: rows}
	}
	many := make([]model.ClassifyRowInput, 501)
	for i := range many {
		many[i] = model.ClassifyRowInput{Key: strings.Repeat("k", i+1), Type: "income"}
	}
	bad := map[string]model.ClassifyRowsRequest{
		"no rows":                  req(),
		"501 rows":                 req(many...),
		"bad run id":               {RunID: "nope", Rows: []model.ClassifyRowInput{ok}},
		"bad account id":           {RunID: runID, AccountID: strp("nope"), Rows: []model.ClassifyRowInput{ok}},
		"empty key":                req(model.ClassifyRowInput{Key: " ", Type: "expense"}),
		"key duplicate after trim": req(ok, model.ClassifyRowInput{Key: " 0 ", Type: "expense"}),
		"duplicate key":            req(ok, ok),
		"transfer type":            req(model.ClassifyRowInput{Key: "0", Type: "transfer"}),
		"long text":                req(model.ClassifyRowInput{Key: "0", Type: "expense", Text: strings.Repeat("é", 501)}),
		"long payee":               req(model.ClassifyRowInput{Key: "0", Type: "expense", Payee: strp(strings.Repeat("é", 201))}),
	}
	for name, r := range bad {
		if r.Validate() == nil {
			t.Errorf("%s: want a validation error", name)
		}
	}
	good := req(ok, model.ClassifyRowInput{Key: "1", Type: "income", Text: " " + strings.Repeat("é", 500) + " ", Payee: strp(strings.Repeat("é", 200))})
	good.AccountID = strp(acct1)
	if err := good.Validate(); err != nil {
		t.Errorf("good request: %v", err)
	}
	if err := req(many[:500]...).Validate(); err != nil {
		t.Errorf("500 rows: %v", err)
	}
}

func TestClassifyRowsResult_JSON(t *testing.T) {
	id := "0d000000-0000-0000-0000-000000000001"
	res := model.ClassifyRowsResult{CanCreate: true, AISkipped: "off", Rows: []model.ClassifyRowResult{
		{Key: "0", Category: &model.ClassifyEntity{ID: &id, Name: "Coffee", By: "rule"}, Payee: &model.ClassifyEntity{Name: "Cafe", By: "ai", IsNew: true},
			Tag: &model.ClassifyRef{ID: id, Name: "Treat"}, Labels: []model.ClassifyRef{{ID: id, Name: "Work"}}},
		{Key: "1", Labels: []model.ClassifyRef{}},
	}}
	got, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"rows":[` +
		`{"key":"0","skip":false,"skipRuleId":null,"category":{"id":"` + id + `","name":"Coffee","by":"rule","isNew":false},"payee":{"id":null,"name":"Cafe","by":"ai","isNew":true},"tag":{"id":"` + id + `","name":"Treat"},"labels":[{"id":"` + id + `","name":"Work"}]},` +
		`{"key":"1","skip":false,"skipRuleId":null,"category":null,"payee":null,"tag":null,"labels":[]}` +
		`],"aiSkipped":"off","aiCapped":0,"canCreate":true}`
	if string(got) != want {
		t.Errorf("json =\n%s\nwant\n%s", got, want)
	}
}

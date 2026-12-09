package imports_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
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

func classifyCaseRulesOnly(t *testing.T) {
	h := classifySetup(t)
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

func classifyCaseSkipRuleFirst(t *testing.T) {
	h := classifySetup(t)
	v := seedVocab(h, userA)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "description", MatchValue: "bottle", CategoryID: v.coffee})
	skip := h.f.ImportRule(fixture.ImportRule{UserID: userA, Action: "skip", MatchField: "description", MatchValue: "bottle", Priority: 9})
	res, err := classifyRows(t, h, userA, nil, model.ClassifyRowInput{Key: "0", Type: "expense", Text: "Blue Bottle"})
	if err != nil {
		t.Fatal(err)
	}
	r := res.Rows[0]
	// skipped, and still classified so "Import anyway" brings it back categorized
	if !r.Skip || r.SkipRuleID == nil || *r.SkipRuleID != skip || entityID(r.Category) != v.coffee {
		t.Fatalf("row = %+v", r)
	}
}

func classifyCaseSkippedRowsGetAIAnswers(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, Action: "skip", MatchField: "description", MatchValue: "transfer"})
	f.answers["expense:Transfer Shop"] = fileAns{cat: "Coffee"}
	res := classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "Transfer Shop"))
	if r := res.Rows[0]; !r.Skip || r.Category == nil || r.Category.By != "ai" {
		t.Fatalf("row = %+v", r)
	}
}

func classifyCaseNothingAskedCountsNothing(t *testing.T) {
	h, f, facts := classifyAISetup(t)
	l := &countingLimiter{allow: map[string]int{}, reserve: map[string]int{}}
	h.withClassifyLimiter(l, f, facts)
	// no categories, none new allowed, no payees asked: the AI has nothing to do
	res := classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "Starbucks"))
	if l.reserve[imports.RateScopeClassify] != 0 || len(f.calls) != 0 || res.AISkipped != "" {
		t.Fatalf("reserve %d, calls %d, aiSkipped %q", l.reserve[imports.RateScopeClassify], len(f.calls), res.AISkipped)
	}
}

func classifyCaseSourceScopedRuleIgnored(t *testing.T) {
	h := classifySetup(t)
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

func classifyCaseRuleCategoryTypeMismatch(t *testing.T) {
	h := classifySetup(t)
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

func classifyCasePayeeFieldRule(t *testing.T) {
	h := classifySetup(t)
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

func classifyCaseSharedAccountUsesOwnerRules(t *testing.T) {
	h := classifySetup(t)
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

func classifyCaseDeletedAccount(t *testing.T) {
	h := classifySetup(t)
	h.accounts.deleted = true
	_, err := classifyRows(t, h, userA, strp(acct1), model.ClassifyRowInput{Key: "0", Type: "expense", Text: "x"})
	var ve *errs.ValidationError
	if !errors.As(err, &ve) || ve.MsgCode != errs.CodeTransactionAccountDeleted {
		t.Fatalf("err = %v", err)
	}
}

func classifyCaseNoWriteAccess(t *testing.T) {
	h := classifySetup(t)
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

// fileAns is the scripted chat answer for one merchant text of one type:
// cat names an existing category (or a coined name) the prompt listed, and is
// passed on as the key when the prompt did not list it.
type fileAns struct {
	cat, newCat string
	merchants   []string
	wellKnown   bool
}

type fileChoice struct {
	payee      string // a candidate's name, or "none"
	confidence float64
}

type fileAICall struct {
	system, user, schema string
	decision             bool
	deadline             time.Time
}

// fileAI is a provider for classify-rows: CompleteOnce answers from answers by
// "<type>:<merchant text>", Decide from choices by merchant text.
type fileAI struct {
	mu      sync.Mutex
	calls   []fileAICall
	answers map[string]fileAns
	choices map[string]fileChoice
	texts   map[string]string
	errAt   map[int]error
	onCall  func(n int)
}

func (f *fileAI) Complete(context.Context, string, string, string, *ai.Schema) (string, error) {
	return "", errors.New("classify-rows must not call Complete: it retries without a guard")
}

func (f *fileAI) CompleteOnce(ctx context.Context, _, system, user string, schema *ai.Schema) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.calls)
	deadline, _ := ctx.Deadline()
	call := fileAICall{system: system, user: user, deadline: deadline}
	if schema != nil {
		call.schema = schema.Name
	}
	f.calls = append(f.calls, call)
	if f.onCall != nil {
		f.onCall(n)
	}
	if err := f.errAt[n]; err != nil {
		return "", err
	}
	var p struct {
		Type       string
		Categories []struct{ Key, Name string }
		Rows       []struct{ Key, Text string }
	}
	if err := json.Unmarshal([]byte(user), &p); err != nil {
		return "", err
	}
	keyOf := map[string]string{}
	for _, c := range p.Categories {
		keyOf[c.Name] = c.Key
	}
	rows := []map[string]any{}
	for _, r := range p.Rows {
		f.texts[r.Key] = r.Text
		a, ok := f.answers[p.Type+":"+r.Text]
		if !ok {
			continue
		}
		var catKey, newCat any
		if a.cat != "" {
			k, ok := keyOf[a.cat]
			if !ok {
				k = a.cat
			}
			catKey = k
		}
		if a.newCat != "" {
			newCat = a.newCat
		}
		merchants := a.merchants
		if merchants == nil {
			merchants = []string{}
		}
		rows = append(rows, map[string]any{"key": r.Key, "categoryKey": catKey, "newCategory": newCat, "merchants": merchants, "wellKnown": a.wellKnown})
	}
	b, _ := json.Marshal(map[string]any{"type": p.Type, "rows": rows})
	return string(b), nil
}

func (f *fileAI) Decide(_ context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.calls)
	raw, _ := json.Marshal(struct {
		State     any                    `json:"state"`
		Questions map[string]ai.Question `json:"questions"`
	}{req.State, req.Questions})
	var instructions []string
	for _, q := range req.Questions {
		instructions = append(instructions, q.Instructions)
	}
	f.calls = append(f.calls, fileAICall{system: strings.Join(instructions, "\n"), user: string(raw), schema: "decision", decision: true})
	if f.onCall != nil {
		f.onCall(n)
	}
	if err := f.errAt[n]; err != nil {
		return nil, err
	}
	out := map[string]ai.Answer{}
	for id, q := range req.Questions {
		ch, ok := f.choices[f.texts[id]]
		if !ok {
			continue
		}
		choice := ch.payee
		for k, name := range q.Criteria {
			if name == ch.payee && ch.payee != "none" {
				choice = k
			}
		}
		out[id] = ai.Answer{Type: ai.QuestionChoice, Choice: choice, Confidence: ch.confidence}
	}
	return out, nil
}

func (f *fileAI) chats() []fileAICall {
	var out []fileAICall
	for _, c := range f.calls {
		if !c.decision {
			out = append(out, c)
		}
	}
	return out
}

func (f *fileAI) decisions() []fileAICall {
	var out []fileAICall
	for _, c := range f.calls {
		if c.decision {
			out = append(out, c)
		}
	}
	return out
}

func classifyAISetup(t *testing.T) (*harness, *fileAI, fakeFacts) {
	t.Helper()
	h := classifySetup(t)
	f := &fileAI{answers: map[string]fileAns{}, choices: map[string]fileChoice{}, texts: map[string]string{}, errAt: map[int]error{}}
	facts := fakeFacts{userA: {language: "en", timezone: "America/Los_Angeles"}, userB: {language: "de", timezone: "Europe/Berlin"}}
	h.svc.SetSuggester(f, facts)
	h.svc.SetDecider(f)
	return h, f, facts
}

func (h *harness) withClassifyLimiter(l imports.AttemptLimiter, f *fileAI, facts fakeFacts) {
	h.svc = imports.NewService(h.repo, h.accounts, h.conv, h.txns, h.txns, h.entities, l, h.db.TX, clock{now}, imports.DefaultMatcherConfig())
	registerParsers(h.svc)
	h.svc.SetSuggester(f, facts)
	h.svc.SetDecider(f)
}

func classifyWith(t *testing.T, h *harness, caller string, account *string, opts model.ClassifyOptions, rows ...model.ClassifyRowInput) *model.ClassifyRowsResult {
	t.Helper()
	return classifyRun(t, h, caller, account, runID, opts, rows...)
}

func classifyRun(t *testing.T, h *harness, caller string, account *string, run string, opts model.ClassifyOptions, rows ...model.ClassifyRowInput) *model.ClassifyRowsResult {
	t.Helper()
	res, err := h.svc.ClassifyRows(context.Background(), vo.MustParseId(caller), model.ClassifyRowsRequest{AccountID: account, RunID: run, Options: opts, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func expenseRow(key, text string) model.ClassifyRowInput {
	return model.ClassifyRowInput{Key: key, Type: "expense", Text: text}
}

func incomeRow(key, text string) model.ClassifyRowInput {
	return model.ClassifyRowInput{Key: key, Type: "income", Text: text}
}

var (
	aiCategories = model.ClassifyOptions{AICategories: true}
	aiPayees     = model.ClassifyOptions{AIPayees: true}
	aiAll        = model.ClassifyOptions{AICategories: true, NewCategories: true, AIPayees: true, NewPayees: true}
)

func entityID(e *model.ClassifyEntity) string {
	if e == nil || e.ID == nil {
		return ""
	}
	return *e.ID
}

func classifyCaseAICategories(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	v := seedVocab(h, userA)
	f.answers["expense:Starbucks"] = fileAns{cat: "Coffee", merchants: []string{"Starbucks"}, wellKnown: true}
	res := classifyWith(t, h, userA, nil, aiCategories,
		expenseRow("0", "Starbucks 123456"), expenseRow("1", "STARBUCKS 999999"), expenseRow("2", "Corner shop"), expenseRow("3", "123456"))
	if res.AISkipped != "" || res.AICapped != 0 {
		t.Fatalf("result = %+v", res)
	}
	for _, i := range []int{0, 1} {
		c := res.Rows[i].Category
		if entityID(c) != v.coffee || c.Name != "Coffee" || c.By != "ai" || c.IsNew {
			t.Errorf("row %d category = %+v", i, c)
		}
		if res.Rows[i].Payee != nil {
			t.Errorf("row %d payee = %+v without the payee option", i, res.Rows[i].Payee)
		}
	}
	if res.Rows[2].Category != nil || res.Rows[3].Category != nil {
		t.Errorf("unanswered rows = %+v %+v", res.Rows[2], res.Rows[3])
	}
	chats := f.chats()
	if len(chats) != 1 || chats[0].schema != "import_file_classify" || len(f.decisions()) != 0 {
		t.Fatalf("calls = %+v", f.calls)
	}
	if left := time.Until(chats[0].deadline); left < 70*time.Second || left > 75*time.Second {
		t.Errorf("AI deadline in %v, want 75s", left)
	}
	var p struct{ Rows []struct{ Key, Text string } }
	_ = json.Unmarshal([]byte(chats[0].user), &p)
	if len(p.Rows) != 2 || p.Rows[0].Text != "Starbucks" || p.Rows[1].Text != "Corner shop" {
		t.Errorf("merchants = %+v, want one per text", p.Rows)
	}
}

func classifyCaseAICategoryTypeMismatch(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	f.answers["expense:Starbucks"] = fileAns{cat: "Refunds"}
	f.answers["income:Payroll"] = fileAns{cat: "Coffee"}
	res := classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "Starbucks"), incomeRow("1", "Payroll"))
	if res.Rows[0].Category != nil || res.Rows[1].Category != nil {
		t.Fatalf("rows = %+v", res.Rows)
	}
	chats := f.chats()
	if len(chats) != 2 || strings.Contains(chats[0].user, "Refunds") || strings.Contains(chats[1].user, "Coffee") {
		t.Fatalf("prompts = %+v", chats)
	}
}

func classifyCaseRefundAndPurchaseSameMerchant(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	v := seedVocab(h, userA)
	f.answers["expense:Amazon"] = fileAns{cat: "Coffee"}
	f.answers["income:Amazon"] = fileAns{cat: "Refunds"}
	res := classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "Amazon"), incomeRow("1", "Amazon"), expenseRow("2", "AMAZON"))
	if entityID(res.Rows[0].Category) != v.coffee || entityID(res.Rows[2].Category) != v.coffee || entityID(res.Rows[1].Category) != v.refunds {
		t.Fatalf("rows = %+v", res.Rows)
	}
	if n := len(f.chats()); n != 2 {
		t.Fatalf("chat calls = %d, want one per type", n)
	}
}

func classifyCaseNewCategoryOnlyWhenAllowed(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	f.answers["expense:CVS Pharmacy"] = fileAns{newCat: "Health"}
	row := expenseRow("0", "CVS Pharmacy")
	res := classifyWith(t, h, userA, nil, aiCategories, row)
	if res.Rows[0].Category != nil || !strings.Contains(f.calls[0].system, "New categories in this request: not allowed.") {
		t.Fatalf("without the option: %+v", res.Rows[0].Category)
	}
	res = classifyWith(t, h, userA, nil, model.ClassifyOptions{AICategories: true, NewCategories: true}, row)
	c := res.Rows[0].Category
	if c == nil || c.ID != nil || c.Name != "Health" || !c.IsNew || c.By != "ai" {
		t.Fatalf("with the option: %+v", c)
	}
	if !strings.Contains(f.calls[1].system, "New categories in this request: allowed.") {
		t.Error("the prompt must allow new categories")
	}
	// the create option alone does not ask the AI about categories
	res = classifyWith(t, h, userA, nil, model.ClassifyOptions{NewCategories: true}, row)
	if res.Rows[0].Category != nil || len(f.calls) != 2 || res.AISkipped != "off" {
		t.Fatalf("create option alone: %+v, calls %d", res, len(f.calls))
	}
}

func classifyCaseNewCategoryHiddenWithoutCreateRight(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userB)
	h.accounts.shared = true
	f.answers["expense:CVS Pharmacy"] = fileAns{newCat: "Health"}
	opts := model.ClassifyOptions{AICategories: true, NewCategories: true}
	res := classifyWith(t, h, userA, strp(acctB), opts, expenseRow("0", "CVS Pharmacy"))
	if res.CanCreate || res.Rows[0].Category != nil || !strings.Contains(f.calls[0].system, "not allowed") {
		t.Fatalf("user-role member: %+v", res)
	}
	h.accounts.sharedAdmin = true
	res = classifyWith(t, h, userA, strp(acctB), opts, expenseRow("0", "CVS Pharmacy"))
	if c := res.Rows[0].Category; c == nil || c.Name != "Health" || !c.IsNew {
		t.Fatalf("admin: %+v", c)
	}
}

func classifyCaseNewCategoryReused(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	uid := vo.MustParseId(userA)
	old := h.f.Category(fixture.Category{UserID: userA, Name: "Old stuff"})
	h.entities.categories[uid] = append(h.entities.categories[uid], model.ImportNamed{ID: old, Name: "Old stuff", OwnerID: userA, Archived: true})
	var rows []model.ClassifyRowInput
	for i := 1; i <= 101; i++ {
		rows = append(rows, expenseRow(fmt.Sprint(i), named("Shop", i)))
	}
	f.answers["expense:"+named("Shop", 1)] = fileAns{newCat: "Health"}
	f.answers["expense:"+named("Shop", 2)] = fileAns{newCat: " health "}
	f.answers["expense:"+named("Shop", 3)] = fileAns{newCat: "old  STUFF"}
	f.answers["expense:"+named("Shop", 4)] = fileAns{newCat: "coffee"}
	f.answers["expense:"+named("Shop", 101)] = fileAns{cat: "Health"}
	res := classifyWith(t, h, userA, nil, model.ClassifyOptions{AICategories: true, NewCategories: true}, rows...)
	for _, i := range []int{0, 1, 100} {
		if c := res.Rows[i].Category; c == nil || c.ID != nil || c.Name != "Health" || !c.IsNew {
			t.Errorf("row %d category = %+v, want the new Health", i, c)
		}
	}
	if c := res.Rows[2].Category; entityID(c) != old || c.IsNew || c.Name != "Old stuff" {
		t.Errorf("archived name: %+v", c)
	}
	if c := res.Rows[3].Category; c == nil || c.IsNew || c.Name != "Coffee" {
		t.Errorf("existing name: %+v", c)
	}
	chats := f.chats()
	if len(chats) != 2 {
		t.Fatalf("chat calls = %d, want two batches", len(chats))
	}
	if !strings.Contains(chats[1].user, `{"key":"n1","name":"Health"}`) || strings.Contains(chats[1].user, `"n2"`) || strings.Contains(chats[0].user, `"n1"`) {
		t.Errorf("second batch prompt = %s", chats[1].user)
	}
}

func classifyCaseRulesWinOverAI(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	v := seedVocab(h, userA)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "description", MatchValue: "blue bottle", CategoryID: v.coffee, PayeeID: v.payee})
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "description", MatchValue: "sightglass", CategoryID: v.coffee})
	f.answers["expense:BLUE BOTTLE"] = fileAns{cat: "Coffee"}
	f.answers["expense:SIGHTGLASS"] = fileAns{newCat: "Cafes", merchants: []string{"Sightglass"}, wellKnown: true}
	f.answers["expense:PHILZ"] = fileAns{cat: "Coffee"}
	res := classifyWith(t, h, userA, nil, aiAll, expenseRow("0", "BLUE BOTTLE"), expenseRow("1", "SIGHTGLASS"), expenseRow("2", "PHILZ"))
	if c := res.Rows[0].Category; c == nil || c.By != "rule" || res.Rows[0].Payee.By != "rule" {
		t.Errorf("rule row = %+v", res.Rows[0])
	}
	r := res.Rows[1]
	if r.Category == nil || r.Category.By != "rule" || entityID(r.Category) != v.coffee {
		t.Errorf("rule category replaced: %+v", r.Category)
	}
	if r.Payee == nil || r.Payee.By != "ai" || r.Payee.Name != "Sightglass" || !r.Payee.IsNew {
		t.Errorf("payee the rule left empty = %+v", r.Payee)
	}
	if c := res.Rows[2].Category; c == nil || c.By != "ai" {
		t.Errorf("AI row = %+v", c)
	}
	if strings.Contains(f.calls[0].user, "BLUE BOTTLE") {
		t.Error("a row the rules filled must not reach the AI")
	}
}

func classifyCasePayeeExactAndDecision(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	v := seedVocab(h, userA)
	philz := h.payee(t, userA, "Philz Coffee")
	h.payee(t, userA, "Philz Tea")
	f.answers["expense:BLUE BOTTLE"] = fileAns{merchants: []string{"Blue Bottle"}}
	f.answers["expense:PHILZ"] = fileAns{merchants: []string{"Philz"}, wellKnown: true}
	f.choices["PHILZ"] = fileChoice{payee: "Philz Coffee", confidence: 0.9}
	res := classifyWith(t, h, userA, nil, aiPayees, expenseRow("0", "BLUE BOTTLE 1234"), expenseRow("1", "PHILZ"))
	if p := res.Rows[0].Payee; entityID(p) != v.payee || p.Name != "Blue Bottle" || p.By != "ai" || p.IsNew {
		t.Errorf("exact payee = %+v", p)
	}
	if p := res.Rows[1].Payee; entityID(p) != philz || p.Name != "Philz Coffee" || p.By != "ai" {
		t.Errorf("decided payee = %+v", p)
	}
	if res.Rows[0].Category != nil || res.Rows[1].Category != nil {
		t.Error("categories without the category option")
	}
	if !strings.Contains(f.calls[0].user, `"categories":[]`) {
		t.Errorf("a payee-only request sends no categories: %s", f.calls[0].user)
	}
	d := f.decisions()
	if len(d) != 1 || strings.Contains(d[0].user, "Blue Bottle") || !strings.Contains(d[0].user, "Philz Tea") {
		t.Fatalf("decisions = %+v", d)
	}
}

func classifyCaseNewPayeeNoCandidates(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	f.answers["expense:STARBUCKS"] = fileAns{merchants: []string{"Starbucks"}, wellKnown: true}
	f.answers["expense:CORNER CAFE"] = fileAns{merchants: []string{"Corner Cafe"}}
	rows := []model.ClassifyRowInput{expenseRow("0", "STARBUCKS"), expenseRow("1", "CORNER CAFE")}
	res := classifyWith(t, h, userA, nil, model.ClassifyOptions{AIPayees: true, NewPayees: true}, rows...)
	if p := res.Rows[0].Payee; p == nil || p.ID != nil || p.Name != "Starbucks" || !p.IsNew || p.By != "ai" {
		t.Errorf("well-known merchant = %+v", p)
	}
	if res.Rows[1].Payee != nil {
		t.Errorf("a local merchant gets no new payee: %+v", res.Rows[1].Payee)
	}
	if len(f.decisions()) != 0 {
		t.Error("no candidates, no decision")
	}
	if res = classifyWith(t, h, userA, nil, aiPayees, rows...); res.Rows[0].Payee != nil {
		t.Errorf("without the create option: %+v", res.Rows[0].Payee)
	}
}

func classifyCaseNewPayeeLowConfidence(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	h.payee(t, userA, "Starbucks Reserve")
	f.answers["expense:STARBUCKS"] = fileAns{merchants: []string{"Starbucks"}, wellKnown: true}
	opts := model.ClassifyOptions{AIPayees: true, NewPayees: true}
	f.choices["STARBUCKS"] = fileChoice{payee: "none", confidence: 0.3}
	if res := classifyWith(t, h, userA, nil, opts, expenseRow("0", "STARBUCKS")); res.Rows[0].Payee != nil {
		t.Fatalf("an unsure none: %+v", res.Rows[0].Payee)
	}
	f.choices["STARBUCKS"] = fileChoice{payee: "none", confidence: 0.9}
	if res := classifyWith(t, h, userA, nil, opts, expenseRow("0", "STARBUCKS")); res.Rows[0].Payee == nil || res.Rows[0].Payee.Name != "Starbucks" || !res.Rows[0].Payee.IsNew {
		t.Fatalf("a confident none: %+v", res.Rows[0].Payee)
	}
}

func classifyCaseOwnerOptedOut(t *testing.T) {
	for name, fact := range map[string]ownerFact{"ai off": {aiOff: true}, "readonly": {readonly: true}, "fill off": {fillOff: true}} {
		t.Run(name, func(t *testing.T) {
			h, f, facts := classifyAISetup(t)
			v := seedVocab(h, userB)
			h.f.ImportRule(fixture.ImportRule{UserID: userB, MatchField: "description", MatchValue: "bottle", CategoryID: v.coffee})
			h.accounts.shared = true
			facts[userB] = fact
			f.answers["expense:PHILZ"] = fileAns{cat: "Coffee"}
			res := classifyWith(t, h, userA, strp(acctB), aiAll, expenseRow("0", "Blue Bottle"), expenseRow("1", "PHILZ"))
			if len(f.calls) != 0 || res.AISkipped != "off" || res.Rows[1].Category != nil {
				t.Fatalf("calls = %d, result = %+v", len(f.calls), res)
			}
			if entityID(res.Rows[0].Category) != v.coffee {
				t.Errorf("rules still apply: %+v", res.Rows[0].Category)
			}
		})
	}
}

func classifyCaseCallerOptedOut(t *testing.T) {
	h, f, facts := classifyAISetup(t)
	seedVocab(h, userB)
	h.accounts.shared = true
	facts[userA] = ownerFact{aiOff: true}
	f.answers["expense:PHILZ"] = fileAns{cat: "Coffee"}
	res := classifyWith(t, h, userA, strp(acctB), aiAll, expenseRow("0", "PHILZ"))
	if len(f.calls) != 0 || res.AISkipped != "off" {
		t.Fatalf("shared account: calls = %d, result = %+v", len(f.calls), res)
	}
	res = classifyWith(t, h, userA, nil, aiAll, expenseRow("0", "PHILZ"))
	if len(f.calls) != 0 || res.AISkipped != "off" {
		t.Fatalf("own account: calls = %d, result = %+v", len(f.calls), res)
	}
}

func classifyCaseSuggestFillOff(t *testing.T) {
	h, f, facts := classifyAISetup(t)
	seedVocab(h, userA)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	f.answers["expense:PHILZ"] = fileAns{cat: "Coffee"}
	res := classifyWith(t, h, userA, nil, aiAll, expenseRow("0", "PHILZ"))
	if len(f.calls) != 0 || res.AISkipped != "off" || res.Rows[0].Category != nil {
		t.Fatalf("calls = %d, result = %+v", len(f.calls), res)
	}
}

func classifyCaseSwitchOffBetweenCalls(t *testing.T) {
	h, f, facts := classifyAISetup(t)
	v := seedVocab(h, userA)
	h.payee(t, userA, "Philz Coffee")
	h.payee(t, userA, "Philz Tea")
	f.answers["expense:PHILZ"] = fileAns{cat: "Coffee", merchants: []string{"Philz"}}
	f.answers["income:ACME PAYROLL"] = fileAns{cat: "Refunds"}
	f.choices["PHILZ"] = fileChoice{payee: "Philz Coffee", confidence: 0.9}
	f.onCall = func(n int) {
		if n == 0 {
			facts[userA] = ownerFact{fillOff: true}
		}
	}
	res := classifyWith(t, h, userA, nil, aiAll, expenseRow("0", "PHILZ"), incomeRow("1", "ACME PAYROLL"))
	if len(f.calls) != 1 {
		t.Fatalf("calls = %+v, want only the first", f.calls)
	}
	if entityID(res.Rows[0].Category) != v.coffee {
		t.Errorf("the answer received is kept: %+v", res.Rows[0].Category)
	}
	if res.Rows[0].Payee != nil || res.Rows[1].Category != nil || res.AISkipped != "off" {
		t.Errorf("result = %+v", res)
	}
}

func classifyCaseSchemaRetryGuarded(t *testing.T) {
	rejected := fmt.Errorf("%w: %w", ai.ErrSchemaRejected, &ai.HTTPError{StatusCode: 400, Dialect: "openai"})
	t.Run("retried without the schema", func(t *testing.T) {
		h, f, _ := classifyAISetup(t)
		v := seedVocab(h, userA)
		f.answers["expense:PHILZ"] = fileAns{cat: "Coffee"}
		f.errAt[0] = rejected
		res := classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "PHILZ"))
		if len(f.calls) != 2 || f.calls[0].schema != "import_file_classify" || f.calls[1].schema != "" || f.calls[0].user != f.calls[1].user {
			t.Fatalf("calls = %+v", f.calls)
		}
		if entityID(res.Rows[0].Category) != v.coffee || res.AISkipped != "" {
			t.Fatalf("result = %+v", res)
		}
	})
	t.Run("switched off before the retry", func(t *testing.T) {
		h, f, facts := classifyAISetup(t)
		seedVocab(h, userA)
		f.answers["expense:PHILZ"] = fileAns{cat: "Coffee"}
		f.errAt[0] = rejected
		f.onCall = func(n int) { facts[userA] = ownerFact{aiOff: true} }
		res := classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "PHILZ"))
		if len(f.calls) != 1 || res.AISkipped != "off" || res.Rows[0].Category != nil {
			t.Fatalf("calls = %d, result = %+v", len(f.calls), res)
		}
	})
}

func classifyCaseRateLimitedOncePerRun(t *testing.T) {
	h, f, facts := classifyAISetup(t)
	seedVocab(h, userA)
	l := &countingLimiter{allow: map[string]int{}, reserve: map[string]int{}}
	h.withClassifyLimiter(l, f, facts)
	f.answers["expense:PHILZ"] = fileAns{cat: "Coffee"}
	classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "PHILZ"))
	classifyWith(t, h, userA, nil, aiCategories, expenseRow("1", "SIGHTGLASS"))
	if l.allow[imports.RateScopeClassify] != 1 || l.reserve[imports.RateScopeClassify] != 1 || len(f.calls) != 2 {
		t.Fatalf("one run: allow %d, reserve %d, calls %d", l.allow[imports.RateScopeClassify], l.reserve[imports.RateScopeClassify], len(f.calls))
	}
	classifyRun(t, h, userA, nil, "0b000000-0000-0000-0000-000000000002", aiCategories, expenseRow("0", "PHILZ"))
	if l.reserve[imports.RateScopeClassify] != 2 {
		t.Fatalf("a new run counts: reserve %d", l.reserve[imports.RateScopeClassify])
	}
	// nothing to ask counts nothing
	classifyRun(t, h, userA, nil, "0b000000-0000-0000-0000-000000000003", aiCategories, expenseRow("0", "123456"))
	classifyRun(t, h, userA, nil, "0b000000-0000-0000-0000-000000000004", model.ClassifyOptions{}, expenseRow("0", "PHILZ"))
	if l.reserve[imports.RateScopeClassify] != 2 {
		t.Fatalf("requests without an AI call count: reserve %d", l.reserve[imports.RateScopeClassify])
	}

	h.withClassifyLimiter(denyScope(imports.RateScopeClassify), f, facts)
	before := len(f.calls)
	res := classifyRun(t, h, userA, nil, "0b000000-0000-0000-0000-000000000005", aiCategories, expenseRow("0", "PHILZ"))
	if res.AISkipped != "limited" || len(f.calls) != before || res.Rows[0].Category != nil {
		t.Fatalf("over the limit: %+v", res)
	}
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

func classifyCaseAIFailureKeepsRules(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	v := seedVocab(h, userA)
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "description", MatchValue: "bottle", CategoryID: v.coffee})
	f.answers["expense:PHILZ"] = fileAns{cat: "Coffee"}
	f.answers["income:ACME"] = fileAns{cat: "Refunds"}
	f.errAt[1] = &ai.HTTPError{StatusCode: 500, Dialect: "openai"}
	logs := captureLog(t)
	res := classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "Blue Bottle"), expenseRow("1", "PHILZ"), incomeRow("2", "ACME"))
	if res.AISkipped != "failed" {
		t.Fatalf("aiSkipped = %q", res.AISkipped)
	}
	if c := res.Rows[0].Category; c == nil || c.By != "rule" {
		t.Errorf("rule row = %+v", c)
	}
	if c := res.Rows[1].Category; c == nil || c.By != "ai" {
		t.Errorf("the answer received before the failure = %+v", c)
	}
	if res.Rows[2].Category != nil {
		t.Errorf("failed call's row = %+v", res.Rows[2].Category)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "err_type=*ai.HTTPError") || !strings.Contains(out, "status=500") {
		t.Errorf("log = %s", out)
	}

	f.errAt = map[int]error{len(f.calls): context.DeadlineExceeded}
	// a new run: the first run's chunks would reuse PHILZ's answer
	res = classifyRun(t, h, userA, nil, "0b000000-0000-0000-0000-000000000009", aiCategories, expenseRow("0", "Blue Bottle"), expenseRow("1", "PHILZ"))
	if res.AISkipped != "failed" || res.Rows[0].Category == nil || res.Rows[1].Category != nil {
		t.Errorf("timeout: %+v", res)
	}
}

func classifyCaseMerchantCap(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	var rows []model.ClassifyRowInput
	for i := 1; i <= 301; i++ {
		rows = append(rows, expenseRow(fmt.Sprint(i), named("Shop", i)))
	}
	rows = append(rows, expenseRow("again", strings.ToUpper(named("Shop", 301))), incomeRow("income", strings.ToLower(named("Shop", 1))), expenseRow("blank", "123456"))
	res := classifyWith(t, h, userA, nil, aiCategories, rows...)
	if res.AICapped != 2 || res.AISkipped != "" {
		t.Fatalf("aiCapped = %d, aiSkipped = %q", res.AICapped, res.AISkipped)
	}
	chats := f.chats()
	if len(chats) != 4 {
		t.Fatalf("chat calls = %d, want 3 expense batches and 1 income", len(chats))
	}
	total := 0
	for _, c := range chats {
		var p struct{ Rows []struct{ Text string } }
		_ = json.Unmarshal([]byte(c.user), &p)
		if len(p.Rows) > 100 {
			t.Errorf("a call carries %d merchants", len(p.Rows))
		}
		for _, r := range p.Rows {
			if strings.EqualFold(r.Text, named("Shop", 301)) {
				t.Error("a merchant beyond the cap reached the AI")
			}
		}
		total += len(p.Rows)
	}
	if total != 301 {
		t.Errorf("merchants asked = %d, want 300 expense and 1 income", total)
	}
}

func classifyCaseProviderPayloadSanitized(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	h.payee(t, userA, "Philz Coffee")
	h.payee(t, userA, "Philz Tea")
	f.answers["expense:PHILZ CARD"] = fileAns{cat: "Coffee", merchants: []string{"Philz"}}
	f.answers["expense:Sightglass"] = fileAns{newCat: "Cafes", merchants: []string{"Sightglass"}, wellKnown: true}
	f.choices["PHILZ CARD"] = fileChoice{payee: "Philz Coffee", confidence: 0.9}
	row := model.ClassifyRowInput{Key: "1", Type: "expense", Text: "secret memo text", Payee: strp("Sightglass 4321")}
	res := classifyWith(t, h, userA, nil, aiAll,
		expenseRow("0", "PHILZ 12.50 bob@example.com 2026-11-03 CARD 123456"), row, incomeRow("2", "Payroll (USD 1,200.00)"))
	if res.Rows[0].Payee == nil || res.Rows[1].Category == nil {
		t.Fatalf("result = %+v", res)
	}
	if len(f.decisions()) != 1 || len(f.chats()) != 2 {
		t.Fatalf("calls = %+v", f.calls)
	}
	uuid := regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	for i, c := range f.calls {
		for _, text := range []string{c.system, c.user} {
			for _, banned := range []string{"12.50", "bob@example.com", "example.com", "2026-11-03", "123456", "4321", "secret memo", "1,200.00", "1,200", "America/Los_Angeles", "Los_Angeles", `"timezone"`, "a@example.test"} {
				if strings.Contains(text, banned) {
					t.Errorf("call %d carries %q: %s", i, banned, text)
				}
			}
			if uuid.MatchString(text) {
				t.Errorf("call %d carries an id: %s", i, text)
			}
		}
	}
}

func classifyCaseNoRowTextInLogs(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	f.answers["expense:PHILZ CARD"] = fileAns{cat: "Nonexistent"}
	logs := captureLog(t)
	classifyWith(t, h, userA, nil, aiAll, expenseRow("0", "PHILZ CARD 12.50"), incomeRow("1", "ACME PAYROLL"))
	f.errAt = map[int]error{len(f.calls): &ai.HTTPError{StatusCode: 502, Dialect: "openai"}}
	classifyRun(t, h, userA, nil, "0b000000-0000-0000-0000-000000000009", aiAll, expenseRow("0", "PHILZ CARD 12.50"))
	out := logs.String()
	if !strings.Contains(out, "ai reply named unknown keys") || !strings.Contains(out, "import classify failed") {
		t.Fatalf("log = %s", out)
	}
	for _, banned := range []string{"PHILZ", "Philz", "ACME", "Nonexistent", "12.50"} {
		if strings.Contains(out, banned) {
			t.Errorf("log carries %q: %s", banned, out)
		}
	}
}

func classifyCaseRunBudget(t *testing.T) {
	h, f, facts := classifyAISetup(t)
	seedVocab(h, userA)
	l := &countingLimiter{allow: map[string]int{}, reserve: map[string]int{}}
	h.withClassifyLimiter(l, f, facts)
	// chunks of more than ten merchants; nothing is answered, so each asks again
	var rows []model.ClassifyRowInput
	for i := range 11 {
		rows = append(rows, expenseRow(fmt.Sprint(i), named("Shop", i)))
	}
	for i := 0; i < 5; i++ {
		classifyWith(t, h, userA, nil, aiCategories, rows...)
	}
	if l.reserve[imports.RateScopeClassify] != 2 || len(f.calls) != 5 {
		t.Fatalf("five chunks of one run: reserve %d, calls %d, want 2 and 5", l.reserve[imports.RateScopeClassify], len(f.calls))
	}
}

func classifyCaseDecisionPartGuarded(t *testing.T) {
	t.Run("caller", func(t *testing.T) {
		h, f, facts := classifyAISetup(t)
		v := seedVocab(h, userA)
		h.payee(t, userA, "Philz Coffee")
		h.payee(t, userA, "Philz Tea")
		f.answers["expense:PHILZ"] = fileAns{cat: "Coffee", merchants: []string{"Philz"}}
		f.choices["PHILZ"] = fileChoice{payee: "Philz Coffee", confidence: 0.9}
		f.onCall = func(n int) { facts[userA] = ownerFact{fillOff: true} }
		res := classifyWith(t, h, userA, nil, aiAll, expenseRow("0", "PHILZ"))
		if len(f.chats()) != 1 || len(f.decisions()) != 0 || res.AISkipped != "off" {
			t.Fatalf("calls = %+v, aiSkipped = %q", f.calls, res.AISkipped)
		}
		if entityID(res.Rows[0].Category) != v.coffee || res.Rows[0].Payee != nil {
			t.Fatalf("row = %+v", res.Rows[0])
		}
	})
	t.Run("owner", func(t *testing.T) {
		h, f, facts := classifyAISetup(t)
		v := seedVocab(h, userB)
		h.payee(t, userB, "Philz Coffee")
		h.payee(t, userB, "Philz Tea")
		h.accounts.shared = true
		f.answers["expense:PHILZ"] = fileAns{cat: "Coffee", merchants: []string{"Philz"}}
		f.choices["PHILZ"] = fileChoice{payee: "Philz Coffee", confidence: 0.9}
		f.onCall = func(n int) { facts[userB] = ownerFact{aiOff: true} }
		res := classifyWith(t, h, userA, strp(acctB), aiAll, expenseRow("0", "PHILZ"))
		if len(f.chats()) != 1 || len(f.decisions()) != 0 || res.AISkipped != "off" {
			t.Fatalf("calls = %+v, aiSkipped = %q", f.calls, res.AISkipped)
		}
		if entityID(res.Rows[0].Category) != v.coffee || res.Rows[0].Payee != nil {
			t.Fatalf("row = %+v", res.Rows[0])
		}
	})
}

func classifyCaseCappedOnlyWhenAIRan(t *testing.T) {
	h, f, facts := classifyAISetup(t)
	seedVocab(h, userA)
	var rows []model.ClassifyRowInput
	for i := 1; i <= 302; i++ {
		rows = append(rows, expenseRow(fmt.Sprint(i), named("Shop", i)))
	}
	h.withClassifyLimiter(denyScope(imports.RateScopeClassify), f, facts)
	if res := classifyWith(t, h, userA, nil, aiCategories, rows...); res.AISkipped != "limited" || res.AICapped != 0 {
		t.Fatalf("limited: %q, capped %d", res.AISkipped, res.AICapped)
	}
	h.withClassifyLimiter(brokenClassifyLimiter{}, f, facts)
	if res := classifyWith(t, h, userA, nil, aiCategories, rows...); res.AISkipped != "failed" || res.AICapped != 0 {
		t.Fatalf("limiter down: %q, capped %d", res.AISkipped, res.AICapped)
	}
	h.withClassifyLimiter(nil, f, facts)
	facts[userA] = ownerFact{fillOff: true}
	if res := classifyWith(t, h, userA, nil, aiCategories, rows...); res.AISkipped != "off" || res.AICapped != 0 {
		t.Fatalf("off: %q, capped %d", res.AISkipped, res.AICapped)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
	facts[userA] = ownerFact{}
	if res := classifyWith(t, h, userA, nil, aiCategories, rows...); res.AICapped != 2 {
		t.Fatalf("ran: capped %d", res.AICapped)
	}
}

type brokenClassifyLimiter struct{}

func (brokenClassifyLimiter) Allow(context.Context, string, string) error {
	return errors.New("limiter down")
}
func (brokenClassifyLimiter) Reserve(string, string) error { return nil }

func classifyCasePayeeCellIsMerchantTextOnlyWhenMatchingPayees(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	row := model.ClassifyRowInput{Key: "0", Type: "expense", Text: "PHILZ COFFEE 1234567", Payee: strp("My Favourite Cafe")}
	classifyWith(t, h, userA, nil, aiCategories, row)
	if len(f.calls) != 1 || !strings.Contains(f.calls[0].user, `"text":"PHILZ COFFEE"`) || strings.Contains(f.calls[0].user, "Favourite") {
		t.Fatalf("categories only: %+v", f.calls)
	}
	classifyWith(t, h, userA, nil, model.ClassifyOptions{AICategories: true, AIPayees: true}, row)
	if len(f.calls) != 2 || !strings.Contains(f.calls[1].user, `"text":"My Favourite Cafe"`) || strings.Contains(f.calls[1].user, "PHILZ") {
		t.Fatalf("matching payees: %+v", f.calls[1])
	}
}

func classifyCaseRunChunksReuseAnswersAndNewNames(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	f.answers["expense:Shop A"] = fileAns{newCat: "Health"}
	f.answers["expense:Starbucks"] = fileAns{cat: "Coffee", merchants: []string{"Starbucks"}, wellKnown: true}
	f.answers["expense:Shop B"] = fileAns{newCat: "health"}
	first := classifyWith(t, h, userA, nil, aiAll, expenseRow("0", "Shop A"), expenseRow("1", "Starbucks"))
	if c := first.Rows[0].Category; c == nil || c.Name != "Health" || !c.IsNew {
		t.Fatalf("chunk 1 = %+v", c)
	}
	second := classifyWith(t, h, userA, nil, aiAll, expenseRow("2", "STARBUCKS"), expenseRow("3", "Shop B"))
	chats := f.chats()
	if len(chats) != 2 {
		t.Fatalf("chat calls = %d, want one per chunk", len(chats))
	}
	if strings.Contains(strings.ToLower(chats[1].user), "starbucks") {
		t.Errorf("chunk 2 asked again about a merchant chunk 1 answered: %s", chats[1].user)
	}
	if !strings.Contains(chats[1].user, `{"key":"n1","name":"Health"}`) {
		t.Errorf("chunk 2 is not offered chunk 1's new name: %s", chats[1].user)
	}
	if c := second.Rows[0].Category; c == nil || c.Name != "Coffee" || c.By != "ai" {
		t.Errorf("reused category = %+v", c)
	}
	if p := second.Rows[0].Payee; p == nil || p.Name != "Starbucks" || !p.IsNew {
		t.Errorf("reused payee = %+v", p)
	}
	if c := second.Rows[1].Category; c == nil || c.Name != "Health" || !c.IsNew {
		t.Errorf("chunk 2's new name = %+v, want chunk 1's spelling", c)
	}

	// everything already answered: no provider call, no count
	before := len(f.calls)
	again := classifyWith(t, h, userA, nil, aiAll, expenseRow("4", "Shop A"))
	if len(f.calls) != before || again.AISkipped != "" || again.Rows[0].Category == nil || again.Rows[0].Category.Name != "Health" {
		t.Errorf("fully answered chunk: calls %d→%d, %+v", before, len(f.calls), again.Rows[0])
	}
}

func classifyCaseRunMemoHoldsOnlyForItsContext(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	f.answers["expense:Starbucks"] = fileAns{cat: "Coffee", merchants: []string{"Starbucks"}, wellKnown: true}
	classifyWith(t, h, userA, nil, aiAll, expenseRow("0", "Starbucks"))
	classifyWith(t, h, userA, nil, aiCategories, expenseRow("1", "Starbucks"))
	if n := len(f.chats()); n != 2 {
		t.Errorf("other options reused the run's answers: chat calls %d", n)
	}
}

func classifyCaseRunAnswerWithoutCategoriesIsAskedAgainForOne(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	v := seedVocab(h, userA)
	// chunk 1: the rule fills the category, so only the payee is asked
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchField: "payee", MatchValue: "card", CategoryID: v.coffee})
	f.answers["expense:Starbucks"] = fileAns{cat: "Coffee", merchants: []string{"Starbucks"}}
	opts := model.ClassifyOptions{AICategories: true, AIPayees: true}
	payee := func(key, cell string) model.ClassifyRowInput {
		r := expenseRow(key, "x")
		r.Payee = strp(cell)
		return r
	}
	classifyWith(t, h, userA, nil, opts, payee("0", "Starbucks card"))
	if strings.Contains(f.chats()[0].user, `"Coffee"`) {
		t.Fatalf("chunk 1 listed categories: %s", f.chats()[0].user)
	}
	res := classifyWith(t, h, userA, nil, opts, payee("1", "Starbucks"))
	if n := len(f.chats()); n != 2 {
		t.Fatalf("chat calls = %d, want the category asked", n)
	}
	if c := res.Rows[0].Category; c == nil || c.Name != "Coffee" {
		t.Errorf("category = %+v", c)
	}
}

func classifyCaseNothingToPickAsksNothing(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	f.answers["expense:Starbucks"] = fileAns{newCat: "Coffee", merchants: []string{"Starbucks"}, wellKnown: true}
	res := classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "Starbucks"))
	if len(f.calls) != 0 || res.Rows[0].Category != nil {
		t.Fatalf("no categories, none new allowed: calls %d, %+v", len(f.calls), res.Rows[0].Category)
	}
	res = classifyRun(t, h, userA, nil, "0b000000-0000-0000-0000-000000000009", model.ClassifyOptions{AICategories: true, AIPayees: true, NewPayees: true}, expenseRow("0", "Starbucks"))
	chats := f.chats()
	if len(chats) != 1 || !strings.Contains(chats[0].user, `"categories":[]`) {
		t.Fatalf("payees still need the merchant names: %+v", chats)
	}
	if res.Rows[0].Category != nil || res.Rows[0].Payee == nil || res.Rows[0].Payee.Name != "Starbucks" {
		t.Errorf("row = %+v", res.Rows[0])
	}
	res = classifyRun(t, h, userA, nil, "0b000000-0000-0000-0000-00000000000a", model.ClassifyOptions{AICategories: true, NewCategories: true}, expenseRow("0", "Starbucks"))
	if c := res.Rows[0].Category; c == nil || c.Name != "Coffee" || !c.IsNew {
		t.Errorf("with new names allowed the AI is asked: %+v", c)
	}
}

func classifyCaseRunAnswersTakeNoPlaceUnderTheCap(t *testing.T) {
	h, f, _ := classifyAISetup(t)
	seedVocab(h, userA)
	f.answers["expense:Shop A"] = fileAns{cat: "Coffee"}
	classifyWith(t, h, userA, nil, aiCategories, expenseRow("a", "Shop A"))
	var rows []model.ClassifyRowInput
	for i := range 300 {
		rows = append(rows, expenseRow(fmt.Sprint(i), named("New", i)))
	}
	rows = append(rows, expenseRow("late", "SHOP A"))
	res := classifyWith(t, h, userA, nil, aiCategories, rows...)
	if c := res.Rows[300].Category; c == nil || c.Name != "Coffee" {
		t.Errorf("a merchant the run answered, past the cap: %+v", c)
	}
	if res.AICapped != 0 {
		t.Errorf("aiCapped = %d, want 0", res.AICapped)
	}
}

func classifyCaseSmallAsksCannotAmplify(t *testing.T) {
	h, f, facts := classifyAISetup(t)
	seedVocab(h, userA)
	l := &countingLimiter{allow: map[string]int{}, reserve: map[string]int{}}
	h.withClassifyLimiter(l, f, facts)
	reserved := func() int { return l.reserve[imports.RateScopeClassify] }

	f.answers["expense:PHILZ"] = fileAns{cat: "Coffee"}
	classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "PHILZ"))
	for range 5 {
		if res := classifyWith(t, h, userA, nil, aiCategories, expenseRow("0", "PHILZ")); res.Rows[0].Category == nil {
			t.Fatal("the run's answer is reused")
		}
	}
	if reserved() != 1 || len(f.calls) != 1 {
		t.Fatalf("the same answered row asked again: reserve %d, calls %d, want 1 and 1", reserved(), len(f.calls))
	}

	// a row the AI left unanswered, asked again and again, is charged as a chunk each time
	for range 6 {
		classifyWith(t, h, userA, nil, aiCategories, expenseRow("1", "GHOST"))
	}
	if reserved() < 2 {
		t.Fatalf("re-asking a sent merchant rode for free: reserve %d", reserved())
	}

	// new rows one by one: the count's provider-call budget runs out and the run counts again
	before := reserved()
	for i := range 13 {
		classifyRun(t, h, userA, nil, "0b000000-0000-0000-0000-00000000000b", aiCategories, expenseRow(fmt.Sprint(i), named("Fresh", i)))
	}
	if reserved()-before != 2 {
		t.Fatalf("13 single new rows: %d counts, want 2 (12 calls per count)", reserved()-before)
	}
}

// TestClassify runs the classify cases on one migrated database: a database per
// case made the package too slow on PostgreSQL. Each case gets a fresh harness
// (fresh fakes and service) on it; the rules a case wrote are removed after it.
func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		run  func(*testing.T)
	}{
		{"RulesOnly", classifyCaseRulesOnly},
		{"SkipRuleFirst", classifyCaseSkipRuleFirst},
		{"SkippedRowsGetAIAnswers", classifyCaseSkippedRowsGetAIAnswers},
		{"NothingAskedCountsNothing", classifyCaseNothingAskedCountsNothing},
		{"SourceScopedRuleIgnored", classifyCaseSourceScopedRuleIgnored},
		{"RuleCategoryTypeMismatch", classifyCaseRuleCategoryTypeMismatch},
		{"PayeeFieldRule", classifyCasePayeeFieldRule},
		{"SharedAccountUsesOwnerRules", classifyCaseSharedAccountUsesOwnerRules},
		{"DeletedAccount", classifyCaseDeletedAccount},
		{"NoWriteAccess", classifyCaseNoWriteAccess},
		{"AICategories", classifyCaseAICategories},
		{"AICategoryTypeMismatch", classifyCaseAICategoryTypeMismatch},
		{"RefundAndPurchaseSameMerchant", classifyCaseRefundAndPurchaseSameMerchant},
		{"NewCategoryOnlyWhenAllowed", classifyCaseNewCategoryOnlyWhenAllowed},
		{"NewCategoryHiddenWithoutCreateRight", classifyCaseNewCategoryHiddenWithoutCreateRight},
		{"NewCategoryReused", classifyCaseNewCategoryReused},
		{"RulesWinOverAI", classifyCaseRulesWinOverAI},
		{"PayeeExactAndDecision", classifyCasePayeeExactAndDecision},
		{"NewPayeeNoCandidates", classifyCaseNewPayeeNoCandidates},
		{"NewPayeeLowConfidence", classifyCaseNewPayeeLowConfidence},
		{"OwnerOptedOut", classifyCaseOwnerOptedOut},
		{"CallerOptedOut", classifyCaseCallerOptedOut},
		{"SuggestFillOff", classifyCaseSuggestFillOff},
		{"SwitchOffBetweenCalls", classifyCaseSwitchOffBetweenCalls},
		{"SchemaRetryGuarded", classifyCaseSchemaRetryGuarded},
		{"RateLimitedOncePerRun", classifyCaseRateLimitedOncePerRun},
		{"AIFailureKeepsRules", classifyCaseAIFailureKeepsRules},
		{"MerchantCap", classifyCaseMerchantCap},
		{"ProviderPayloadSanitized", classifyCaseProviderPayloadSanitized},
		{"NoRowTextInLogs", classifyCaseNoRowTextInLogs},
		{"RunBudget", classifyCaseRunBudget},
		{"DecisionPartGuarded", classifyCaseDecisionPartGuarded},
		{"CappedOnlyWhenAIRan", classifyCaseCappedOnlyWhenAIRan},
		{"PayeeCellIsMerchantTextOnlyWhenMatchingPayees", classifyCasePayeeCellIsMerchantTextOnlyWhenMatchingPayees},
		{"RunChunksReuseAnswersAndNewNames", classifyCaseRunChunksReuseAnswersAndNewNames},
		{"RunMemoHoldsOnlyForItsContext", classifyCaseRunMemoHoldsOnlyForItsContext},
		{"RunAnswerWithoutCategoriesIsAskedAgainForOne", classifyCaseRunAnswerWithoutCategoriesIsAskedAgainForOne},
		{"NothingToPickAsksNothing", classifyCaseNothingToPickAsksNothing},
		{"RunAnswersTakeNoPlaceUnderTheCap", classifyCaseRunAnswersTakeNoPlaceUnderTheCap},
		{"SmallAsksCannotAmplify", classifyCaseSmallAsksCannotAmplify},
	}
	shared := setup(t)
	classifyDB = shared.db
	t.Cleanup(func() { classifyDB = nil })
	for _, c := range cases {
		t.Run(c.name, c.run)
		shared.db.Exec(t, "DELETE FROM import_rules")
	}
}

// classifyDB is the database TestClassify shares among its cases; nil runs a
// case on a database of its own.
var classifyDB *dbtest.DB

// classifySetup is setup on the shared classify database: the users, accounts
// and source setup seeds are already there.
func classifySetup(t *testing.T) *harness {
	t.Helper()
	if classifyDB == nil {
		return setup(t)
	}
	db := classifyDB
	f := fixture.New(t, db).At(now)
	repo := importsrepo.NewRepo(db.Engine, db.TX)
	h := &harness{repo: repo, accounts: &fakeAccounts{db: db}, conv: &fakeConverter{}, txns: &fakeTxns{db: db, builder: f}, entities: newFakeEntities(), lim: &limiter{}, f: f, db: db}
	h.svc = imports.NewService(repo, h.accounts, h.conv, h.txns, h.txns, h.entities, nil, db.TX, clock{now}, imports.DefaultMatcherConfig())
	registerParsers(h.svc)
	return h
}

// named is a merchant text unique per i without a number in it: the merchant
// text drops numbers standing on their own ("Shop 12" would read "Shop").
func named(prefix string, i int) string {
	var b []byte
	for n := i + 1; n > 0; n = (n - 1) / 26 {
		b = append([]byte{byte('a' + (n-1)%26)}, b...)
	}
	return prefix + " " + string(b)
}

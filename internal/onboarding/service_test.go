package onboarding_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/onboarding"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	me       = "11111111-1111-1111-1111-111111111111"
	budgetID = "019a0000-0000-7000-8000-0000000000b0"
	cash     = "019a0000-0000-7000-8000-000000000001"
	deposit  = "019a0000-0000-7000-8000-000000000002"
	gone     = "019a0000-0000-7000-8000-000000000003"
	theirs   = "019a0000-0000-7000-8000-000000000004"
)

type fakeBudgets struct {
	marked []vo.Id
}

func (f *fakeBudgets) MarkSavingsMembers(_ context.Context, _, _ vo.Id, ids []vo.Id) error {
	f.marked = append(f.marked, ids...)
	return nil
}

type fakeAccounts struct{}

func (fakeAccounts) AccountsByIDs(_ context.Context, ids []vo.Id) ([]model.OnboardingAccount, error) {
	all := map[string]model.OnboardingAccount{
		cash:    {ID: cash, OwnerID: me, Name: "Wallet", CurrencyCode: "EUR"},
		deposit: {ID: deposit, OwnerID: me, Name: "Tagesgeld", CurrencyCode: "CHF"},
		gone:    {ID: gone, OwnerID: me, Name: "Old savings", CurrencyCode: "EUR", IsDeleted: true},
		theirs:  {ID: theirs, OwnerID: "22222222-2222-2222-2222-222222222222", Name: "Their savings", CurrencyCode: "USD"},
	}
	var out []model.OnboardingAccount
	for _, id := range ids {
		if a, ok := all[id.String()]; ok {
			out = append(out, a)
		}
	}
	return out, nil
}

type fakeTimezones struct {
	aiOff, iconsOff bool
	language        string
}

func (f fakeTimezones) StoredLanguage(context.Context, vo.Id) (string, error) { return f.language, nil }

func (fakeTimezones) StoredTimezone(context.Context, vo.Id) (string, error) {
	return "Europe/Zurich", nil
}

func (f fakeTimezones) AIInactive(context.Context, vo.Id) (bool, error) { return f.aiOff, nil }

func (f fakeTimezones) IconAIInactive(context.Context, vo.Id) (bool, error) {
	return f.aiOff || f.iconsOff, nil
}

type denyLimiter struct{}

func (denyLimiter) Allow(context.Context, string, string) error {
	return errs.NewTooManyRequests("Too many attempts. Try again later.")
}
func (denyLimiter) Reserve(string, string) error { return nil }

// captureLogs sends slog's default logger to a buffer for the test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// fakeCategorySteps owns an expense category (id cash) and an income one
// (id deposit).
type fakeCategorySteps struct{ onboarding.CategorySteps }

func (fakeCategorySteps) OwnCategories(context.Context, vo.Id) ([]model.CategoryResult, error) {
	return []model.CategoryResult{{Id: cash, Name: "Loan", Type: "expense"}, {Id: deposit, Name: "Salary", Type: "income"}}, nil
}

func newSvc(d onboarding.Decider, l onboarding.AttemptLimiter) (*onboarding.Service, *fakeBudgets) {
	b := &fakeBudgets{}
	svc := onboarding.NewService(b, fakeAccounts{}, fakeTimezones{})
	svc.SetSteps(onboarding.Steps{Categories: fakeCategorySteps{}})
	if d != nil {
		svc.SetDecider(d, l)
	}
	svc.SetRunner(func(job func()) { job() })
	return svc, b
}

var allIDs = []string{cash, deposit, gone, theirs}

func ids(raw ...string) []vo.Id {
	out := make([]vo.Id, 0, len(raw))
	for _, r := range raw {
		out = append(out, vo.MustParseId(r))
	}
	return out
}

func schedule(ctx context.Context, svc *onboarding.Service, accountIDs ...string) {
	svc.Schedule(ctx, vo.MustParseId(me), vo.MustParseId(budgetID), ids(accountIDs...))
}

type savingsState struct {
	Timezone, Language string
	Accounts           []struct{ Key, Name, Currency string }
}

type fakeDecider struct {
	calls  int
	state  string
	asked  map[string]ai.Question
	answer func(ctx context.Context, st savingsState) (map[string]ai.Answer, error)
}

func (f *fakeDecider) Decide(ctx context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	f.calls++
	raw, err := json.Marshal(req.State)
	if err != nil {
		return nil, err
	}
	f.state, f.asked = string(raw), req.Questions
	var st savingsState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	if f.answer == nil {
		return map[string]ai.Answer{}, nil
	}
	return f.answer(ctx, st)
}

// answering answers each account by its name; an unnamed account gets no answer.
func answering(byName map[string]ai.Answer) *fakeDecider {
	return &fakeDecider{answer: func(_ context.Context, st savingsState) (map[string]ai.Answer, error) {
		out := map[string]ai.Answer{}
		for _, a := range st.Accounts {
			if ans, ok := byName[a.Name]; ok {
				out[a.Key] = ans
			}
		}
		return out, nil
	}}
}

func noul(v float64) ai.Answer { return ai.Answer{Type: ai.QuestionNoul, Noul: v} }

// fourAccounts are four own live accounts, keyed a1..a4 in this order.
type fourAccounts struct{}

const (
	acc1 = "019a0000-0000-7000-8000-0000000000d1"
	acc2 = "019a0000-0000-7000-8000-0000000000d2"
	acc3 = "019a0000-0000-7000-8000-0000000000d3"
	acc4 = "019a0000-0000-7000-8000-0000000000d4"
)

func (fourAccounts) AccountsByIDs(context.Context, []vo.Id) ([]model.OnboardingAccount, error) {
	var out []model.OnboardingAccount
	for i, id := range []string{acc1, acc2, acc3, acc4} {
		out = append(out, model.OnboardingAccount{ID: id, OwnerID: me, Name: []string{"One", "Two", "Three", "Four"}[i], CurrencyCode: "EUR"})
	}
	return out, nil
}

func newSavingsSvc(d onboarding.Decider, l onboarding.AttemptLimiter) (*onboarding.Service, *fakeBudgets) {
	b := &fakeBudgets{}
	svc := onboarding.NewService(b, fakeAccounts{}, fakeTimezones{})
	if d != nil {
		svc.SetDecider(d, l)
	}
	svc.SetRunner(func(job func()) { job() })
	return svc, b
}

func TestClassify_MarksAccountsAtThreshold(t *testing.T) {
	d := &fakeDecider{answer: func(context.Context, savingsState) (map[string]ai.Answer, error) {
		return map[string]ai.Answer{
			"a1": noul(0.5),
			"a2": noul(0.49),
			"a3": {Type: "refusal", Noul: 1},
		}, nil
	}}
	b := &fakeBudgets{}
	svc := onboarding.NewService(b, fourAccounts{}, fakeTimezones{})
	svc.SetDecider(d, nil)
	svc.SetRunner(func(job func()) { job() })
	schedule(context.Background(), svc, acc1, acc2, acc3, acc4)
	if d.calls != 1 || len(d.asked) != 4 {
		t.Fatalf("calls = %d, asked = %v", d.calls, d.asked)
	}
	if len(b.marked) != 1 || b.marked[0].String() != acc1 {
		t.Fatalf("marked = %v", b.marked)
	}
}

func TestClassify_NoDeciderNoCall(t *testing.T) {
	svc, b := newSavingsSvc(nil, nil)
	schedule(context.Background(), svc, allIDs...)
	if len(b.marked) != 0 {
		t.Fatalf("marked = %v", b.marked)
	}
}

func TestClassify_AnswersOnlyOwnLiveAccounts(t *testing.T) {
	d := answering(map[string]ai.Answer{"Tagesgeld": noul(0.9), "Wallet": noul(0.1)})
	svc, b := newSavingsSvc(d, nil)
	schedule(reqctx.WithLanguage(context.Background(), "de"), svc, allIDs...)
	if len(b.marked) != 1 || b.marked[0].String() != deposit {
		t.Fatalf("marked = %v", b.marked)
	}
	var st savingsState
	if err := json.Unmarshal([]byte(d.state), &st); err != nil {
		t.Fatal(err)
	}
	if st.Timezone != "Europe/Zurich" || st.Language != "de" {
		t.Fatalf("state = %+v", st)
	}
	if len(st.Accounts) != 2 || st.Accounts[0].Key != "a1" || st.Accounts[1].Key != "a2" || st.Accounts[0].Currency != "EUR" || st.Accounts[1].Name != "Tagesgeld" || st.Accounts[1].Currency != "CHF" {
		t.Fatalf("accounts = %+v", st.Accounts)
	}
	if len(d.asked) != 2 || d.asked["a1"].Type != ai.QuestionNoul || d.asked["a2"].Type != ai.QuestionNoul {
		t.Fatalf("asked = %+v", d.asked)
	}
	sent := d.state
	for _, q := range d.asked {
		sent += q.Instructions
	}
	for _, leak := range []string{cash, deposit, theirs, gone, "Their savings", "Old savings", "profile", "USD"} {
		if strings.Contains(sent, leak) {
			t.Fatalf("request carries %q: %s", leak, sent)
		}
	}
}

func TestClassify_ExplicitTimezoneWins(t *testing.T) {
	d := answering(nil)
	svc, b := newSavingsSvc(d, nil)
	loc, _ := time.LoadLocation("Asia/Tokyo")
	schedule(reqctx.WithExplicitLocation(context.Background(), loc), svc, allIDs...)
	if !strings.Contains(d.state, `"timezone":"Asia/Tokyo"`) || len(b.marked) != 0 {
		t.Fatalf("state = %s, marked = %v", d.state, b.marked)
	}
}

func TestClassify_NoAccountsAsksNothing(t *testing.T) {
	d := answering(nil)
	svc, _ := newSavingsSvc(d, nil)
	schedule(context.Background(), svc)
	if d.calls != 0 {
		t.Fatal("AI asked with no new account")
	}
}

func TestClassify_FailuresChangeNothing(t *testing.T) {
	cases := map[string]*fakeDecider{
		"error": {answer: func(context.Context, savingsState) (map[string]ai.Answer, error) {
			return nil, errors.New("boom")
		}},
		"wrong type": answering(map[string]ai.Answer{"Tagesgeld": {Type: ai.QuestionChoice, Noul: 1, Choice: "true", Confidence: 1}}),
		"refusal":    answering(map[string]ai.Answer{"Tagesgeld": {Type: "refusal", Noul: 1}}),
		"below":      answering(map[string]ai.Answer{"Tagesgeld": noul(0.2)}),
		// The job's deadline is at most 15 s away; one that runs out flags nothing.
		"timeout": {answer: func(ctx context.Context, st savingsState) (map[string]ai.Answer, error) {
			if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > 15*time.Second {
				return map[string]ai.Answer{"a2": noul(1)}, nil
			}
			return nil, context.DeadlineExceeded
		}},
		"panic": {answer: func(context.Context, savingsState) (map[string]ai.Answer, error) { panic("boom") }},
	}
	for name, d := range cases {
		t.Run(name, func(t *testing.T) {
			svc, b := newSavingsSvc(d, nil)
			schedule(context.Background(), svc, allIDs...)
			if len(b.marked) != 0 {
				t.Fatalf("marked = %v", b.marked)
			}
		})
	}
}

// manyAccounts are n own live accounts; the i-th (from 1) is keyed a<i>.
type manyAccounts struct{ n int }

func (m manyAccounts) id(i int) string { return fmt.Sprintf("019a0000-0000-7000-8000-%012d", i) }

func (m manyAccounts) AccountsByIDs(context.Context, []vo.Id) ([]model.OnboardingAccount, error) {
	var out []model.OnboardingAccount
	for i := 1; i <= m.n; i++ {
		out = append(out, model.OnboardingAccount{ID: m.id(i), OwnerID: me, Name: fmt.Sprintf("Account %d", i), CurrencyCode: "EUR"})
	}
	return out, nil
}

// More accounts than one request carries go in several requests; a failed one
// loses only its own answers: what arrived is applied, and the failure is
// logged with its type only.
func TestClassify_PartialAnswersApplyAndTheFailureIsLogged(t *testing.T) {
	accounts := manyAccounts{n: ai.MaxDecisionQuestions + 1}
	var mu sync.Mutex
	var sizes []int
	dec := decideFunc(func(_ context.Context, req ai.DecisionRequest) (map[string]ai.Answer, error) {
		mu.Lock()
		sizes = append(sizes, len(req.Questions))
		mu.Unlock()
		if len(req.Questions) > 1 {
			return nil, errors.New("boom Account 7")
		}
		out := map[string]ai.Answer{}
		for k := range req.Questions {
			out[k] = noul(1)
		}
		return out, nil
	})
	b := &fakeBudgets{}
	svc := onboarding.NewService(b, accounts, fakeTimezones{})
	svc.SetDecider(dec, nil)
	svc.SetRunner(func(job func()) { job() })
	logs := captureLogs(t)
	schedule(context.Background(), svc, cash)
	sort.Ints(sizes)
	if len(sizes) != 2 || sizes[0] != 1 || sizes[1] != ai.MaxDecisionQuestions {
		t.Fatalf("request sizes = %v", sizes)
	}
	// Sorted keys put a99 alone in the second request.
	if len(b.marked) != 1 || b.marked[0].String() != accounts.id(99) {
		t.Fatalf("marked = %v", b.marked)
	}
	if !strings.Contains(logs.String(), `msg="onboarding savings classification failed"`) || strings.Contains(logs.String(), "Account 7") {
		t.Fatalf("logs = %s", logs.String())
	}
}

type decideFunc func(ctx context.Context, req ai.DecisionRequest) (map[string]ai.Answer, error)

func (f decideFunc) Decide(ctx context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	return f(ctx, req)
}

func TestClassify_OnlyForeignOrDeletedAsksNothing(t *testing.T) {
	d := answering(nil)
	svc, _ := newSavingsSvc(d, nil)
	schedule(context.Background(), svc, gone, theirs)
	if d.calls != 0 {
		t.Fatalf("AI asked %d times", d.calls)
	}
}

func TestClassify_OptedOutUserStartsNoJob(t *testing.T) {
	d := answering(map[string]ai.Answer{"Tagesgeld": noul(1)})
	b := &fakeBudgets{}
	svc := onboarding.NewService(b, fakeAccounts{}, fakeTimezones{aiOff: true})
	svc.SetDecider(d, nil)
	svc.SetRunner(func(job func()) { job() })
	schedule(context.Background(), svc, allIDs...)
	if len(b.marked) != 0 || d.calls != 0 {
		t.Fatalf("marked = %v, calls = %d", b.marked, d.calls)
	}
}

// The icons switch governs icons only: the savings classification still runs.
func TestClassify_IconsOffStillClassifies(t *testing.T) {
	d := answering(map[string]ai.Answer{"Tagesgeld": noul(1)})
	b := &fakeBudgets{}
	svc := onboarding.NewService(b, fakeAccounts{}, fakeTimezones{iconsOff: true})
	svc.SetDecider(d, nil)
	svc.SetRunner(func(job func()) { job() })
	schedule(context.Background(), svc, allIDs...)
	if d.calls != 1 || len(b.marked) == 0 {
		t.Fatalf("marked = %v, calls = %d", b.marked, d.calls)
	}
}

// optOutAfter reads "on" for the first n preference reads, then "off".
type optOutAfter struct {
	fakeTimezones
	n, reads int
}

func (f *optOutAfter) AIInactive(context.Context, vo.Id) (bool, error) {
	f.reads++
	return f.reads > f.n, nil
}

func (f *optOutAfter) IconAIInactive(ctx context.Context, id vo.Id) (bool, error) {
	return f.AIInactive(ctx, id)
}

func TestClassify_OptOutAfterSchedulingSendsNothing(t *testing.T) {
	d := answering(map[string]ai.Answer{"Tagesgeld": noul(1)})
	b := &fakeBudgets{}
	svc := onboarding.NewService(b, fakeAccounts{}, &optOutAfter{n: 1})
	svc.SetDecider(d, nil)
	svc.SetRunner(func(job func()) { job() })
	schedule(context.Background(), svc, allIDs...)
	if len(b.marked) != 0 || d.calls != 0 {
		t.Fatalf("marked = %v, calls = %d", b.marked, d.calls)
	}
}

func TestClassify_OverTheCapSkipsTheJob(t *testing.T) {
	d := answering(map[string]ai.Answer{"Tagesgeld": noul(1)})
	svc, b := newSavingsSvc(d, denyLimiter{})
	schedule(context.Background(), svc, allIDs...)
	if len(b.marked) != 0 || d.calls != 0 {
		t.Fatalf("marked = %v, calls = %d", b.marked, d.calls)
	}
}

// The option is re-read before each part: opting out after the first part
// sends no further part, and each part carries only its own accounts.
func TestClassify_OptOutMidRequestSendsNoMoreParts(t *testing.T) {
	accounts := manyAccounts{n: ai.MaxDecisionQuestions + 1}
	var mu sync.Mutex
	var sent []int
	dec := decideFunc(func(_ context.Context, req ai.DecisionRequest) (map[string]ai.Answer, error) {
		raw, _ := json.Marshal(req.State)
		var st savingsState
		_ = json.Unmarshal(raw, &st)
		mu.Lock()
		sent = append(sent, len(req.Questions))
		mu.Unlock()
		if len(st.Accounts) != len(req.Questions) {
			t.Errorf("state carries %d accounts for %d questions", len(st.Accounts), len(req.Questions))
		}
		return map[string]ai.Answer{}, nil
	})
	b := &fakeBudgets{}
	// one read reserves the job, one lets the first part go
	svc := onboarding.NewService(b, accounts, &turnsOffAfter{n: 2})
	svc.SetDecider(dec, nil)
	svc.SetRunner(func(job func()) { job() })
	schedule(context.Background(), svc, cash)
	if len(sent) != 1 {
		t.Fatalf("parts sent = %v, want only the one asked before the opt-out", sent)
	}
}

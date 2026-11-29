package onboarding_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/icons"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/onboarding"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

type iconCategories struct {
	onboarding.CategorySteps
	rows []model.CategoryResult
}

func (f iconCategories) OwnCategories(context.Context, vo.Id) ([]model.CategoryResult, error) {
	return f.rows, nil
}

func (iconCategories) ReplaceIcon(context.Context, vo.Id, vo.Id, string, string) (bool, error) {
	return true, nil
}

type iconAccounts struct {
	onboarding.AccountSteps
	rows []model.OnboardingAccount
}

func (f iconAccounts) OwnLiveAccounts(context.Context, vo.Id) ([]model.OnboardingAccount, error) {
	return f.rows, nil
}

func (iconAccounts) ReplaceIcon(context.Context, vo.Id, vo.Id, string, string) (bool, error) {
	return true, nil
}

type countingLimiter struct {
	mu     sync.Mutex
	scopes []string
}

func (*countingLimiter) Allow(context.Context, string, string) error { return nil }
func (l *countingLimiter) Reserve(scope, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.scopes = append(l.scopes, scope)
	return nil
}

// iconDecider records every icon decision request and answers each asked
// item by its name (answer), plus any extra answers.
type iconDecider struct {
	mu     sync.Mutex
	reqs   []iconRequest
	answer func(name string) ai.Answer
	extra  map[string]ai.Answer
}

type iconRequest struct {
	state struct {
		Timezone, Language string
		Items              []struct{ Key, Name, Type, Currency string }
	}
	raw       string
	questions map[string]ai.Question
}

func (d *iconDecider) Decide(_ context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	raw, err := json.Marshal(req.State)
	if err != nil {
		return nil, err
	}
	r := iconRequest{raw: string(raw), questions: req.Questions}
	if err := json.Unmarshal(raw, &r.state); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.reqs = append(d.reqs, r)
	answer, extra := d.answer, d.extra
	d.mu.Unlock()
	out := map[string]ai.Answer{}
	for _, it := range r.state.Items {
		if _, asked := req.Questions[it.Key]; asked && answer != nil {
			out[it.Key] = answer(it.Name)
		}
	}
	maps.Copy(out, extra)
	return out, nil
}

// kind is "categories" or "accounts", from the request's question keys.
func (r iconRequest) kind() string {
	for k := range r.questions {
		if strings.HasPrefix(k, "c") {
			return "categories"
		}
	}
	return "accounts"
}

// asked lists the names of the items the request asks about, sorted.
func (r iconRequest) asked() []string {
	var out []string
	for _, it := range r.state.Items {
		if _, ok := r.questions[it.Key]; ok {
			out = append(out, it.Name)
		}
	}
	sort.Strings(out)
	return out
}

func (d *iconDecider) requests() []iconRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]iconRequest(nil), d.reqs...)
}

func choice(icon string, confidence float64) ai.Answer {
	return ai.Answer{Type: ai.QuestionChoice, Choice: icon, Confidence: confidence}
}

// distinctAnswers picks a different AI icon for every item name it is asked
// about, at confidence.
func distinctAnswers(confidence float64) func(name string) ai.Answer {
	var mu sync.Mutex
	picked := map[string]string{}
	return func(name string) ai.Answer {
		mu.Lock()
		defer mu.Unlock()
		if _, ok := picked[name]; !ok {
			picked[name] = icons.AIChoices[len(picked)]
		}
		return choice(picked[name], confidence)
	}
}

// fakeTimers holds scheduled callbacks until the test fires them.
type fakeTimers struct {
	mu      sync.Mutex
	pending []*fakeTimer
	delays  []time.Duration
}

type fakeTimer struct {
	f       func()
	stopped bool
}

func (ft *fakeTimers) schedule(d time.Duration, f func()) func() bool {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	t := &fakeTimer{f: f}
	ft.pending = append(ft.pending, t)
	ft.delays = append(ft.delays, d)
	return func() bool {
		ft.mu.Lock()
		defer ft.mu.Unlock()
		was := !t.stopped
		t.stopped = true
		return was
	}
}

func (ft *fakeTimers) fire() {
	ft.mu.Lock()
	run := ft.pending
	ft.pending = nil
	ft.mu.Unlock()
	for _, t := range run {
		if !t.stopped {
			t.f()
		}
	}
}

var uuidPattern = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

const (
	cat1  = "019a0000-0000-7000-8000-0000000000c1"
	cat2  = "019a0000-0000-7000-8000-0000000000c2"
	cat3  = "019a0000-0000-7000-8000-0000000000c3"
	acct1 = "019a0000-0000-7000-8000-0000000000a1"
	acct2 = "019a0000-0000-7000-8000-0000000000a2"
)

func newIconSvc(aiOff bool) (*onboarding.Service, *iconDecider, *countingLimiter, *fakeTimers) {
	return newIconSvcWith(fakeTimezones{aiOff: aiOff})
}

func newIconSvcWith(users onboarding.UserFacts) (*onboarding.Service, *iconDecider, *countingLimiter, *fakeTimers) {
	ai, lim, timers := &iconDecider{}, &countingLimiter{}, &fakeTimers{}
	svc := onboarding.NewService(&fakeBudgets{}, fakeAccounts{}, users)
	svc.SetDecider(ai, lim)
	svc.SetRunner(func(job func()) { job() })
	svc.SetScheduler(timers.schedule)
	var cats []model.CategoryResult
	for i, id := range []string{cat1, cat2, cat3} {
		cats = append(cats, model.CategoryResult{Id: id, Name: []string{"Food", "Rent", "Fun"}[i], Type: "expense", Icon: model.ImportCategoryIcon})
	}
	svc.SetSteps(onboarding.Steps{
		Categories: iconCategories{rows: cats},
		Accounts: iconAccounts{rows: []model.OnboardingAccount{
			{ID: acct1, OwnerID: me, Name: "Visa", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
			{ID: acct2, OwnerID: me, Name: "Cash", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
		}},
	})
	return svc, ai, lim, timers
}

// A large CSV arrives in chunks; the icons of everything the chunks created
// are asked for once, after the last chunk, and count once against the icon
// cap (never the savings job's).
func TestIconReview_ChunksOfOneImportAskOnce(t *testing.T) {
	svc, ai, lim, timers := newIconSvc(false)
	ctx := reqctx.WithLanguage(context.Background(), "de")
	user := vo.MustParseId(me)
	svc.ReviewImportedIcons(ctx, user, ids(cat1), ids(acct1))
	svc.ReviewImportedIcons(ctx, user, ids(cat2), nil)
	svc.ReviewImportedIcons(ctx, user, ids(cat3), ids(acct2))
	if len(ai.requests()) != 0 || len(lim.scopes) != 0 {
		t.Fatalf("asked before the import went quiet: %d calls, %v", len(ai.requests()), lim.scopes)
	}
	for _, d := range timers.delays {
		if d != 15*time.Second {
			t.Fatalf("quiet period = %s", d)
		}
	}
	timers.fire()
	if len(ai.requests()) != 2 {
		t.Fatalf("calls = %d, want one categories and one accounts request", len(ai.requests()))
	}
	if len(lim.scopes) != 1 || lim.scopes[0] != onboarding.RateScopeIcons || onboarding.RateScopeIcons == onboarding.RateScopeClassify {
		t.Fatalf("reservations = %v", lim.scopes)
	}
	for _, r := range ai.requests() {
		want := map[string]string{"categories": "Food,Fun,Rent", "accounts": "Cash,Visa"}[r.kind()]
		if got := strings.Join(r.asked(), ","); got != want {
			t.Fatalf("%s asked = %s", r.kind(), got)
		}
		if !strings.Contains(r.raw, `"language":"de"`) {
			t.Fatalf("state = %s", r.raw)
		}
	}

	// the next import starts a fresh review
	svc.ReviewImportedIcons(ctx, user, ids(cat1), nil)
	timers.fire()
	if len(ai.requests()) != 3 || len(lim.scopes) != 2 {
		t.Fatalf("calls = %d, reservations = %v", len(ai.requests()), lim.scopes)
	}
}

func TestIconReview_OptedOutAtTheEndAsksNothing(t *testing.T) {
	svc, ai, lim, timers := newIconSvc(true)
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat1), ids(acct1))
	timers.fire()
	if len(ai.requests()) != 0 || len(lim.scopes) != 0 {
		t.Fatalf("calls = %d, reservations = %v", len(ai.requests()), lim.scopes)
	}
}

// jsonKeyPaths lists every key path in a JSON document ("accounts[].name").
func jsonKeyPaths(t *testing.T, raw string) string {
	t.Helper()
	var doc any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				path := k
				if prefix != "" {
					path = prefix + "." + k
				}
				seen[path] = true
				walk(path, child)
			}
		case []any:
			for _, child := range x {
				walk(prefix+"[]", child)
			}
		}
	}
	walk("", doc)
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// Every onboarding prompt carries only names, types, currency codes, the
// language and the timezone, plus the short per-request keys its answer
// refers to; no entity id (no UUID) reaches a prompt.
func TestPrompts_SendOnlyTheAllowlist(t *testing.T) {
	svc, ai, _, timers := newIconSvc(false)
	ctx := reqctx.WithLanguage(context.Background(), "de")
	svc.ReviewImportedIcons(ctx, vo.MustParseId(me), ids(cat1), ids(acct1))
	timers.fire()
	d := answering(nil)
	csvc, _ := newSavingsSvc(d, nil)
	schedule(ctx, csvc, cash, deposit)

	want := map[string]string{
		"categories": "items,items[].key,items[].name,items[].type,language,timezone",
		"accounts":   "items,items[].currency,items[].key,items[].name,language,timezone",
	}
	reqs := ai.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	sent := []string{d.state}
	for _, r := range reqs {
		if got := jsonKeyPaths(t, r.raw); got != want[r.kind()] {
			t.Fatalf("%s state keys = %s", r.kind(), got)
		}
		sent = append(sent, r.raw)
		for _, q := range r.questions {
			sent = append(sent, q.Instructions)
		}
	}
	if got := jsonKeyPaths(t, d.state); got != "accounts,accounts[].currency,accounts[].key,accounts[].name,language,timezone" {
		t.Fatalf("savings state keys = %s", got)
	}
	for _, q := range d.asked {
		sent = append(sent, q.Instructions)
	}
	for _, text := range sent {
		if uuidPattern.MatchString(text) {
			t.Fatalf("a request carries a UUID: %s", text)
		}
	}
}

// A chunk that creates nothing still shows the import is going on: it keeps
// a pending review waiting, and starts none of its own.
func TestIconReview_EmptyChunksKeepTheReviewWaiting(t *testing.T) {
	svc, ai, lim, timers := newIconSvc(false)
	ctx := context.Background()
	user := vo.MustParseId(me)
	svc.ReviewImportedIcons(ctx, user, nil, nil)
	timers.fire()
	if len(ai.requests()) != 0 || len(lim.scopes) != 0 || len(timers.delays) != 0 {
		t.Fatalf("an empty chunk with nothing pending scheduled a review: %d calls, %d timers", len(ai.requests()), len(timers.delays))
	}
	svc.ReviewImportedIcons(ctx, user, ids(cat1), nil)
	for range 2 {
		svc.ReviewImportedIcons(ctx, user, nil, nil)
	}
	svc.ReviewImportedIcons(ctx, user, ids(cat2), ids(acct1))
	timers.fire()
	if len(ai.requests()) != 2 || len(lim.scopes) != 1 || len(timers.delays) != 4 {
		t.Fatalf("calls = %d, reservations = %v, timers = %d", len(ai.requests()), lim.scopes, len(timers.delays))
	}
	for _, r := range ai.requests() {
		if got := strings.Join(r.asked(), ","); r.kind() == "categories" && got != "Food,Rent" {
			t.Fatalf("categories asked = %v", got)
		}
	}
}

// flakyOptOut fails the opt-out read the first fails times.
type flakyOptOut struct {
	mu    sync.Mutex
	fails int
}

func (*flakyOptOut) StoredTimezone(context.Context, vo.Id) (string, error) { return "UTC", nil }
func (f *flakyOptOut) AIInactive(context.Context, vo.Id) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fails > 0 {
		f.fails--
		return false, errors.New("db down")
	}
	return false, nil
}

// A failed preference read keeps the pending review and tries once more; a
// second failure drops it. A real opt-out drops it at once.
func TestIconReview_TransientFailureRetriesOnce(t *testing.T) {
	user := vo.MustParseId(me)
	t.Run("recovers", func(t *testing.T) {
		svc, ai, lim, timers := newIconSvcWith(&flakyOptOut{fails: 1})
		svc.ReviewImportedIcons(context.Background(), user, ids(cat1), ids(acct1))
		timers.fire()
		if len(ai.requests()) != 0 || len(timers.pending) != 1 {
			t.Fatalf("calls = %d, rescheduled = %d", len(ai.requests()), len(timers.pending))
		}
		timers.fire()
		if len(ai.requests()) != 2 || len(lim.scopes) != 1 {
			t.Fatalf("calls = %d, reservations = %v", len(ai.requests()), lim.scopes)
		}
	})
	t.Run("gives up", func(t *testing.T) {
		svc, ai, _, timers := newIconSvcWith(&flakyOptOut{fails: 5})
		svc.ReviewImportedIcons(context.Background(), user, ids(cat1), nil)
		timers.fire()
		timers.fire()
		if len(ai.requests()) != 0 || len(timers.pending) != 0 {
			t.Fatalf("calls = %d, still scheduled = %d", len(ai.requests()), len(timers.pending))
		}
	})
	t.Run("a new chunk gets its own retry", func(t *testing.T) {
		svc, ai, _, timers := newIconSvcWith(&flakyOptOut{fails: 2})
		svc.ReviewImportedIcons(context.Background(), user, ids(cat1), nil)
		timers.fire() // first failure: retried once
		svc.ReviewImportedIcons(context.Background(), user, ids(cat2), nil)
		timers.fire() // second failure: still a retry, the ids are new
		if len(timers.pending) != 1 {
			t.Fatalf("a re-armed review was dropped on its first failure")
		}
		timers.fire()
		if len(ai.requests()) != 1 {
			t.Fatalf("calls = %d", len(ai.requests()))
		}
	})
	t.Run("opted out", func(t *testing.T) {
		svc, _, _, timers := newIconSvc(true)
		svc.ReviewImportedIcons(context.Background(), user, ids(cat1), nil)
		timers.fire()
		if len(timers.pending) != 0 {
			t.Fatalf("an opt-out rescheduled the review")
		}
	})
}

// A request that runs longer than the quiet period holds the earlier chunk's
// pending review; a failed request releases it too.
func TestIconReview_HeldWhileALaterRequestIsInFlight(t *testing.T) {
	svc, ai, _, timers := newIconSvc(false)
	ctx := context.Background()
	user := vo.MustParseId(me)
	svc.ReviewImportedIcons(ctx, user, ids(cat1), ids(acct1))
	release := svc.ImportStarted(user)
	timers.fire() // the old quiet period runs out during the slow request
	if len(ai.requests()) != 0 {
		t.Fatalf("review fired mid-import: %d calls", len(ai.requests()))
	}
	svc.ReviewImportedIcons(ctx, user, ids(cat2), nil)
	timers.fire()
	if len(ai.requests()) != 0 {
		t.Fatalf("review fired while a request was still in flight: %d calls", len(ai.requests()))
	}
	release()
	timers.fire()
	if len(ai.requests()) != 2 {
		t.Fatalf("calls = %d, want one categories and one accounts request", len(ai.requests()))
	}

	// a failing request releases without a commit and the pending ids still run
	svc.ReviewImportedIcons(ctx, user, ids(cat1), nil)
	release = svc.ImportStarted(user)
	release()
	release()
	timers.fire()
	if len(ai.requests()) != 3 {
		t.Fatalf("calls = %d after a failed request", len(ai.requests()))
	}
}

type replacement struct{ id, from, to string }

type recordingReplacer struct {
	mu   sync.Mutex
	done []replacement
}

func (r *recordingReplacer) ReplaceIcon(_ context.Context, _, id vo.Id, from, to string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = append(r.done, replacement{id.String(), from, to})
	return true, nil
}

type replacingCategories struct {
	iconCategories
	*recordingReplacer
}

func (r replacingCategories) ReplaceIcon(ctx context.Context, u, id vo.Id, from, to string) (bool, error) {
	return r.recordingReplacer.ReplaceIcon(ctx, u, id, from, to)
}

type replacingAccounts struct {
	iconAccounts
	*recordingReplacer
}

func (r replacingAccounts) ReplaceIcon(ctx context.Context, u, id vo.Id, from, to string) (bool, error) {
	return r.recordingReplacer.ReplaceIcon(ctx, u, id, from, to)
}

// The answers' keys map back to the ids they stood for; an answer to a key
// the request never asked is dropped.
func TestIconReview_KeysMapBackToIDs(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	cats, accts := &recordingReplacer{}, &recordingReplacer{}
	var catRows []model.CategoryResult
	for i, id := range []string{cat1, cat2} {
		catRows = append(catRows, model.CategoryResult{Id: id, Name: []string{"Food", "Rent"}[i], Type: "expense", Icon: model.ImportCategoryIcon})
	}
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: catRows}, cats},
		Accounts: replacingAccounts{iconAccounts{rows: []model.OnboardingAccount{
			{ID: acct1, OwnerID: me, Name: "Visa", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
			{ID: acct2, OwnerID: me, Name: "Cash", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
		}}, accts},
	})
	dec.answer = func(name string) ai.Answer {
		return map[string]ai.Answer{"Rent": choice("home", 0.8), "Visa": choice("credit_card", 0.6), "Cash": choice("payments", 0.3)}[name]
	}
	dec.extra = map[string]ai.Answer{"c9": choice("pets", 1), cat1: choice("cake", 1)}
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat1, cat2), ids(acct1, acct2))
	timers.fire()
	if len(cats.done) != 1 || cats.done[0] != (replacement{cat2, model.ImportCategoryIcon, "home"}) {
		t.Fatalf("category icons = %+v", cats.done)
	}
	sort.Slice(accts.done, func(i, j int) bool { return accts.done[i].id < accts.done[j].id })
	if len(accts.done) != 2 || accts.done[0] != (replacement{acct1, model.ImportAccountIcon, "credit_card"}) || accts.done[1] != (replacement{acct2, model.ImportAccountIcon, "payments"}) {
		t.Fatalf("account icons = %+v", accts.done)
	}
}

func TestIconReview_RepaintsThePlaceholderAndEveryOldDefault(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	cats, accts := &recordingReplacer{}, &recordingReplacer{}
	catIcons := []string{"radio_button_unchecked", "star", "local_offer", "category", "pets"}
	var catRows []model.CategoryResult
	var catIDs []string
	for i, icon := range catIcons {
		id := fmt.Sprintf("00000000-0000-7000-8000-0000000001%02d", i)
		catIDs = append(catIDs, id)
		catRows = append(catRows, model.CategoryResult{Id: id, Name: "Cat " + icon, Type: "expense", Icon: icon})
	}
	acctIcons := []string{"radio_button_unchecked", "wallet", "credit_card"}
	var acctRows []model.OnboardingAccount
	var acctIDs []string
	for i, icon := range acctIcons {
		id := fmt.Sprintf("00000000-0000-7000-8000-0000000002%02d", i)
		acctIDs = append(acctIDs, id)
		acctRows = append(acctRows, model.OnboardingAccount{ID: id, OwnerID: me, Name: "Acct " + icon, CurrencyCode: "EUR", Icon: icon})
	}
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: catRows}, cats},
		Accounts:   replacingAccounts{iconAccounts{rows: acctRows}, accts},
	})
	dec.answer = distinctAnswers(0.9)
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(catIDs...), ids(acctIDs...))
	timers.fire()
	var gotCats, gotAccts []string
	for _, r := range cats.done {
		gotCats = append(gotCats, r.from)
	}
	for _, r := range accts.done {
		gotAccts = append(gotAccts, r.from)
	}
	slices.Sort(gotCats)
	slices.Sort(gotAccts)
	if strings.Join(gotCats, ",") != "category,local_offer,radio_button_unchecked,star" {
		t.Fatalf("repainted categories from %v", gotCats)
	}
	if strings.Join(gotAccts, ",") != "radio_button_unchecked,wallet" {
		t.Fatalf("repainted accounts from %v", gotAccts)
	}
}

func TestIconReview_RepaintsTheOldDefaultIconButNotAChosenOne(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	cats := &recordingReplacer{}
	rows := []model.CategoryResult{
		{Id: cat1, Name: "Food", Type: "expense", Icon: model.LegacyDefaultIcon},
		{Id: cat2, Name: "Rent", Type: "expense", Icon: "pets"},
	}
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: rows}, cats},
		Accounts:   replacingAccounts{iconAccounts{}, &recordingReplacer{}},
	})
	dec.answer = func(name string) ai.Answer {
		return map[string]ai.Answer{"Food": choice("restaurant", 0.9), "Rent": choice("home", 0.9)}[name]
	}
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat1, cat2), nil)
	timers.fire()
	if len(cats.done) != 1 || cats.done[0] != (replacement{cat1, model.LegacyDefaultIcon, "restaurant"}) {
		t.Fatalf("category icons = %+v", cats.done)
	}
	for _, r := range dec.requests() {
		if got := strings.Join(r.asked(), ","); got != "Food" {
			t.Fatalf("asked = %s: a category with a chosen icon was asked about", got)
		}
	}
}

// 60 categories go out as three requests of at most 25 questions, each over
// the whole catalogue, and every answer applies.
func TestReviewIcons_SplitsAt25(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	cats := &recordingReplacer{}
	var rows []model.CategoryResult
	var created []string
	for i := range 60 {
		id := fmt.Sprintf("019a0000-0000-7000-8000-0000000010%02d", i)
		created = append(created, id)
		rows = append(rows, model.CategoryResult{Id: id, Name: fmt.Sprintf("Category %d", i), Type: "expense", Icon: model.ImportCategoryIcon})
	}
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: rows}, cats},
		Accounts:   replacingAccounts{iconAccounts{}, &recordingReplacer{}},
	})
	dec.answer = distinctAnswers(0.5)
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(created...), nil)
	timers.fire()
	var sizes []int
	for _, r := range dec.requests() {
		sizes = append(sizes, len(r.questions))
		for _, q := range r.questions {
			if q.Type != ai.QuestionChoice || len(q.Criteria) != 255 {
				t.Fatalf("question = %s with %d options", q.Type, len(q.Criteria))
			}
		}
	}
	sort.Ints(sizes)
	if fmt.Sprint(sizes) != "[10 25 25]" {
		t.Fatalf("request sizes = %v", sizes)
	}
	if len(cats.done) != 60 {
		t.Fatalf("applied = %d", len(cats.done))
	}
}

// An answer below iconThreshold, a refusal or an icon outside the catalogue
// leaves the item's icon alone; an answer at the threshold applies.
func TestReviewIcons_SkipsLowAndRefused(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	cats, accts := &recordingReplacer{}, &recordingReplacer{}
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: []model.CategoryResult{
			{Id: cat1, Name: "Food", Type: "expense", Icon: model.ImportCategoryIcon},
			{Id: cat2, Name: "Rent", Type: "expense", Icon: model.ImportCategoryIcon},
			{Id: cat3, Name: "Fun", Type: "expense", Icon: model.ImportCategoryIcon},
		}}, cats},
		Accounts: replacingAccounts{iconAccounts{rows: []model.OnboardingAccount{
			{ID: acct1, OwnerID: me, Name: "Visa", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
			{ID: acct2, OwnerID: me, Name: "Cash", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
		}}, accts},
	})
	dec.answer = func(name string) ai.Answer {
		return map[string]ai.Answer{
			"Food": choice("restaurant", 0.09),
			"Rent": choice("home", 0.1),
			"Fun":  {Type: "refusal", Choice: "celebration", Confidence: 1},
			"Visa": choice("rocket_ship", 1),
			"Cash": {Type: ai.QuestionNoul, Choice: "payments", Confidence: 1},
		}[name]
	}
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat1, cat2, cat3), ids(acct1, acct2))
	timers.fire()
	if len(cats.done) != 1 || cats.done[0] != (replacement{cat2, model.ImportCategoryIcon, "home"}) {
		t.Fatalf("category icons = %+v", cats.done)
	}
	if len(accts.done) != 0 {
		t.Fatalf("account icons = %+v", accts.done)
	}
}

// manyCategories are n own categories still on the import's icon, with ids
// in creation order.
func manyCategories(n int) ([]model.CategoryResult, []string) {
	var rows []model.CategoryResult
	var created []string
	for i := range n {
		id := fmt.Sprintf("019a0000-0000-7000-8000-00000000%04d", i)
		created = append(created, id)
		rows = append(rows, model.CategoryResult{Id: id, Name: fmt.Sprintf("Category %d", i), Type: "expense", Icon: model.ImportCategoryIcon})
	}
	return rows, created
}

// Each part's state holds only the items its questions ask about.
func TestReviewIcons_PartStateHoldsOnlyItsItems(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	rows, created := manyCategories(60)
	svc.SetSteps(onboarding.Steps{Categories: replacingCategories{iconCategories{rows: rows}, &recordingReplacer{}}, Accounts: iconAccounts{}})
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(created...), nil)
	timers.fire()
	reqs := dec.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d", len(reqs))
	}
	for _, r := range reqs {
		var items []string
		for _, it := range r.state.Items {
			items = append(items, it.Key)
		}
		var asked []string
		for k := range r.questions {
			asked = append(asked, k)
		}
		sort.Strings(items)
		sort.Strings(asked)
		if strings.Join(items, ",") != strings.Join(asked, ",") {
			t.Fatalf("state items %v, questions %v", items, asked)
		}
	}
}

// A review asks about at most 100 items, categories first; the rest keep
// their icon.
func TestReviewIcons_CapsAt100(t *testing.T) {
	t.Run("categories", func(t *testing.T) {
		svc, dec, _, timers := newIconSvc(false)
		rows, created := manyCategories(130)
		cats := &recordingReplacer{}
		svc.SetSteps(onboarding.Steps{Categories: replacingCategories{iconCategories{rows: rows}, cats}, Accounts: iconAccounts{}})
		dec.answer = distinctAnswers(0.5)
		svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(created...), ids(acct1))
		timers.fire()
		asked := 0
		for _, r := range dec.requests() {
			if r.kind() != "categories" {
				t.Fatalf("accounts asked past the cap: %v", r.asked())
			}
			asked += len(r.questions)
		}
		if len(dec.requests()) != 4 || asked != 100 || len(cats.done) != 100 {
			t.Fatalf("requests %d, asked %d, applied %d", len(dec.requests()), asked, len(cats.done))
		}
		applied := map[string]bool{}
		for _, d := range cats.done {
			applied[d.id] = true
		}
		if !applied[created[99]] || applied[created[100]] {
			t.Fatal("the cap did not keep the first 100 in order")
		}
	})
	t.Run("then accounts", func(t *testing.T) {
		svc, dec, _, timers := newIconSvc(false)
		rows, created := manyCategories(99)
		svc.SetSteps(onboarding.Steps{Categories: iconCategories{rows: rows}, Accounts: iconAccounts{rows: []model.OnboardingAccount{
			{ID: acct1, OwnerID: me, Name: "Visa", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
			{ID: acct2, OwnerID: me, Name: "Cash", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
		}}})
		svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(created...), ids(acct1, acct2))
		timers.fire()
		var accounts []string
		for _, r := range dec.requests() {
			if r.kind() == "accounts" {
				accounts = append(accounts, r.asked()...)
			}
		}
		if strings.Join(accounts, ",") != "Visa" {
			t.Fatalf("accounts asked = %v", accounts)
		}
	})
}

// turnsOffAfter turns the AI off after its first n reads.
type turnsOffAfter struct {
	mu    sync.Mutex
	n     int
	reads int
}

func (*turnsOffAfter) StoredTimezone(context.Context, vo.Id) (string, error) { return "UTC", nil }
func (o *turnsOffAfter) AIInactive(context.Context, vo.Id) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.reads++
	return o.reads > o.n, nil
}

// The option is re-read before each part: opting out mid-review sends no
// further part.
func TestReviewIcons_OptOutMidReviewSendsNoMoreParts(t *testing.T) {
	// one read reserves the job, one lets the first part go
	svc, dec, _, timers := newIconSvcWith(&turnsOffAfter{n: 2})
	rows, created := manyCategories(60)
	svc.SetSteps(onboarding.Steps{Categories: iconCategories{rows: rows}, Accounts: iconAccounts{}})
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(created...), nil)
	timers.fire()
	if n := len(dec.requests()); n != 1 {
		t.Fatalf("requests = %d, want only the part asked before the opt-out", n)
	}
}

// fakeIconUsage lists one icon per category of the user's.
type fakeIconUsage []string

func (f fakeIconUsage) UsedIcons(context.Context, vo.Id) ([]string, error) {
	return f, nil
}

func assertDistinct(t *testing.T, done []replacement, want int) {
	t.Helper()
	seen := map[string]string{}
	for _, r := range done {
		if prev, dup := seen[r.to]; dup {
			t.Fatalf("%s given to %s and %s", r.to, prev, r.id)
		}
		seen[r.to] = r.id
	}
	if len(done) != want {
		t.Fatalf("applied = %d, want %d", len(done), want)
	}
}

// Every item rates the same icons alike, across three parts: each icon goes
// to one item only, and every item still gets one.
func TestReviewIcons_DistinctAcrossParts(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	rows, created := manyCategories(60)
	cats := &recordingReplacer{}
	svc.SetSteps(onboarding.Steps{Categories: replacingCategories{iconCategories{rows: rows}, cats}, Accounts: iconAccounts{}})
	shared := map[string]float64{"pets": 0.5}
	for _, icon := range icons.AIChoices[:80] {
		if icon != "pets" {
			shared[icon] = 0.2
		}
	}
	dec.answer = func(string) ai.Answer {
		return ai.Answer{Type: ai.QuestionChoice, Choice: "pets", Confidence: 0.5, Probabilities: shared}
	}
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(created...), nil)
	timers.fire()
	if len(dec.requests()) != 3 {
		t.Fatalf("requests = %d", len(dec.requests()))
	}
	assertDistinct(t, cats.done, 60)
}

// An icon any of the user's categories shows is never given, the reviewed
// ones' own included: a reviewed category on an AI icon (star) moves to its
// best free icon rather than keeping it.
func TestReviewIcons_UserIconsAreTaken(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	cats := &recordingReplacer{}
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: []model.CategoryResult{
			{Id: cat1, Name: "Food", Type: "expense", Icon: model.ImportCategoryIcon},
			{Id: cat2, Name: "Gifts", Type: "expense", Icon: model.LegacyStarIcon},
			{Id: cat3, Name: "Market", Type: "expense", Icon: "shopping_cart"},
		}}, cats},
		Accounts: iconAccounts{},
	})
	svc.SetIconUsage(fakeIconUsage{model.ImportCategoryIcon, model.LegacyStarIcon, "shopping_cart"})
	dec.answer = func(name string) ai.Answer {
		return map[string]ai.Answer{
			"Food":  {Type: ai.QuestionChoice, Choice: "shopping_cart", Probabilities: map[string]float64{"shopping_cart": 0.8, "local_grocery_store": 0.2}},
			"Gifts": {Type: ai.QuestionChoice, Choice: "star", Probabilities: map[string]float64{"star": 0.7, "cake": 0.3}},
		}[name]
	}
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat1, cat2), nil)
	timers.fire()
	want := []replacement{{cat1, model.ImportCategoryIcon, "local_grocery_store"}, {cat2, model.LegacyStarIcon, "cake"}}
	if !slices.Equal(cats.done, want) {
		t.Fatalf("category icons = %+v", cats.done)
	}
}

// A reviewed category left without an answer keeps its AI icon, so that icon
// is never given to another category of the same review.
func TestReviewIcons_UnansweredItemKeepsItsIconTaken(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	cats := &recordingReplacer{}
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: []model.CategoryResult{
			{Id: cat1, Name: "Gifts", Type: "expense", Icon: model.LegacyStarIcon},
			{Id: cat2, Name: "Rewards", Type: "expense", Icon: model.PlaceholderIcon},
		}}, cats},
		Accounts: iconAccounts{},
	})
	svc.SetIconUsage(fakeIconUsage{model.LegacyStarIcon, model.PlaceholderIcon})
	dec.answer = func(name string) ai.Answer {
		if name == "Rewards" {
			return ai.Answer{Type: ai.QuestionChoice, Choice: "star", Probabilities: map[string]float64{"star": 0.8, "cake": 0.2}}
		}
		return ai.Answer{Type: "refusal"}
	}
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat1, cat2), nil)
	timers.fire()
	if len(cats.done) != 1 || cats.done[0] != (replacement{cat2, model.PlaceholderIcon, "cake"}) {
		t.Fatalf("category icons = %+v", cats.done)
	}
}

// An icon a reviewed category shows stays taken while another, unreviewed
// category shows it too.
func TestReviewIcons_SharedOldIconStaysTaken(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	cats := &recordingReplacer{}
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: []model.CategoryResult{
			{Id: cat1, Name: "Gifts", Type: "expense", Icon: model.LegacyStarIcon},
		}}, cats},
		Accounts: iconAccounts{},
	})
	svc.SetIconUsage(fakeIconUsage{model.LegacyStarIcon, model.LegacyStarIcon})
	dec.answer = func(string) ai.Answer {
		return ai.Answer{Type: ai.QuestionChoice, Choice: "star", Probabilities: map[string]float64{"star": 0.7, "cake": 0.3}}
	}
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat1), nil)
	timers.fire()
	if len(cats.done) != 1 || cats.done[0] != (replacement{cat1, model.LegacyStarIcon, "cake"}) {
		t.Fatalf("category icons = %+v", cats.done)
	}
}

// Accounts keep each one's own top pick: two accounts may share an icon, and
// an icon another account shows is no obstacle.
func TestReviewIcons_AccountsMayShare(t *testing.T) {
	svc, dec, _, timers := newIconSvc(false)
	accts := &recordingReplacer{}
	svc.SetSteps(onboarding.Steps{
		Categories: iconCategories{},
		Accounts: replacingAccounts{iconAccounts{rows: []model.OnboardingAccount{
			{ID: acct1, OwnerID: me, Name: "Visa", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
			{ID: acct2, OwnerID: me, Name: "Amex", CurrencyCode: "EUR", Icon: model.ImportAccountIcon},
		}}, accts},
	})
	svc.SetIconUsage(fakeIconUsage{"credit_card"})
	dec.answer = func(string) ai.Answer {
		return ai.Answer{Type: ai.QuestionChoice, Choice: "credit_card", Confidence: 0.9, Probabilities: map[string]float64{"credit_card": 0.9, "contactless": 0.1}}
	}
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), nil, ids(acct1, acct2))
	timers.fire()
	if len(accts.done) != 2 || accts.done[0].to != "credit_card" || accts.done[1].to != "credit_card" {
		t.Fatalf("account icons = %+v", accts.done)
	}
}

type failingIconUsage struct{}

func (failingIconUsage) UsedIcons(context.Context, vo.Id) ([]string, error) {
	return nil, errors.New("database is down")
}

// When the category icons in use cannot be read the review writes nothing
// and logs a WARN carrying ids and the error type only.
func TestReviewIcons_UnreadableUsageWritesNothing(t *testing.T) {
	logs := captureLogs(t)
	svc, dec, _, timers := newIconSvc(false)
	cats := &recordingReplacer{}
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: []model.CategoryResult{
			{Id: cat1, Name: "Food", Type: "expense", Icon: model.ImportCategoryIcon},
		}}, cats},
		Accounts: iconAccounts{},
	})
	svc.SetIconUsage(failingIconUsage{})
	dec.answer = func(string) ai.Answer { return choice("restaurant", 0.9) }
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat1), nil)
	timers.fire()
	if len(cats.done) != 0 {
		t.Fatalf("category icons = %+v", cats.done)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "part=categories") || !strings.Contains(out, "err_type=") || strings.Contains(out, "database is down") || strings.Contains(out, "Food") {
		t.Fatalf("logs = %s", out)
	}
}

// liveCategories is a category store whose icons the reviews' writes change,
// read back as the icons in use. UsedIcons holds its answer (briefly) until a
// second reader has read too, so two reviews that are not serialized read the
// same taken set.
type liveCategories struct {
	onboarding.CategorySteps
	mu      sync.Mutex
	rows    []model.CategoryResult
	readers int
	both    chan struct{}
}

func (c *liveCategories) OwnCategories(context.Context, vo.Id) ([]model.CategoryResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.rows), nil
}

func (c *liveCategories) ReplaceIcon(_ context.Context, _, id vo.Id, from, to string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.rows {
		if strings.EqualFold(c.rows[i].Id, id.String()) && c.rows[i].Icon == from {
			c.rows[i].Icon = to
			return true, nil
		}
	}
	return false, nil
}

func (c *liveCategories) UsedIcons(context.Context, vo.Id) ([]string, error) {
	c.mu.Lock()
	var out []string
	for _, r := range c.rows {
		out = append(out, r.Icon)
	}
	if c.readers++; c.readers == 2 {
		close(c.both)
	}
	c.mu.Unlock()
	select {
	case <-c.both:
	case <-time.After(300 * time.Millisecond):
	}
	return out, nil
}

// gatedDecider answers every item pets (then cake), but only once two
// requests are waiting, so two reviews hold their answers at the same time.
type gatedDecider struct {
	mu      sync.Mutex
	waiting int
	both    chan struct{}
}

func (d *gatedDecider) Decide(_ context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	d.mu.Lock()
	if d.waiting++; d.waiting == 2 {
		close(d.both)
	}
	d.mu.Unlock()
	select {
	case <-d.both:
	case <-time.After(2 * time.Second):
	}
	out := map[string]ai.Answer{}
	for key := range req.Questions {
		out[key] = ai.Answer{Type: ai.QuestionChoice, Choice: "pets", Probabilities: map[string]float64{"pets": 0.8, "cake": 0.2}}
	}
	return out, nil
}

// Two category reviews of one user running at once never give the same icon:
// the second reads the taken set after the first has written.
func TestReviewIcons_ConcurrentReviewsStayDistinct(t *testing.T) {
	store := &liveCategories{both: make(chan struct{}), rows: []model.CategoryResult{
		{Id: cat1, Name: "Vet", Type: "expense", Icon: model.PlaceholderIcon},
		{Id: cat2, Name: "Pet food", Type: "expense", Icon: model.PlaceholderIcon},
	}}
	svc := onboarding.NewService(&fakeBudgets{}, fakeAccounts{}, fakeTimezones{})
	svc.SetDecider(&gatedDecider{both: make(chan struct{})}, &countingLimiter{})
	var wg sync.WaitGroup
	svc.SetRunner(func(job func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job()
		}()
	})
	timers := &fakeTimers{}
	svc.SetScheduler(timers.schedule)
	svc.SetSteps(onboarding.Steps{Categories: store, Accounts: iconAccounts{}})
	svc.SetIconUsage(store)
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat1), nil)
	timers.fire()
	svc.ReviewImportedIcons(context.Background(), vo.MustParseId(me), ids(cat2), nil)
	timers.fire()
	wg.Wait()
	got := map[string]string{}
	for _, r := range store.rows {
		got[r.Name] = r.Icon
	}
	if got["Vet"] == got["Pet food"] || got["Vet"] == model.PlaceholderIcon || got["Pet food"] == model.PlaceholderIcon {
		t.Fatalf("icons = %v", got)
	}
}

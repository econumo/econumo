package onboarding_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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

// suggestDecider answers the one question of a suggestion with reply.
type suggestDecider struct {
	mu    sync.Mutex
	calls int
	req   ai.DecisionRequest
	reply func(ctx context.Context) (ai.Answer, error)
}

func (d *suggestDecider) Decide(ctx context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	d.mu.Lock()
	d.calls++
	d.req = req
	d.mu.Unlock()
	if d.reply == nil {
		return map[string]ai.Answer{}, nil
	}
	a, err := d.reply(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]ai.Answer{}
	for k := range req.Questions {
		out[k] = a
	}
	return out, nil
}

func (d *suggestDecider) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

func picking(a ai.Answer) *suggestDecider {
	return &suggestDecider{reply: func(context.Context) (ai.Answer, error) { return a, nil }}
}

func suggest(t *testing.T, svc *onboarding.Service, ctx context.Context, req model.OnboardingSuggestIconRequest) string {
	t.Helper()
	res, err := svc.SuggestIcon(ctx, vo.MustParseId(me), req)
	if err != nil {
		t.Fatalf("SuggestIcon: %v", err)
	}
	return res.Icon
}

var mortgage = model.OnboardingSuggestIconRequest{Kind: "category", Name: " Hypothek ", Type: "expense"}

type suggestState struct {
	Timezone, Language string
	Items              []map[string]string
}

func sentState(t *testing.T, d *suggestDecider) suggestState {
	t.Helper()
	raw, err := json.Marshal(d.req.State)
	if err != nil {
		t.Fatal(err)
	}
	var st suggestState
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestSuggestIcon_NoAISuggestsNothing(t *testing.T) {
	svc, _ := newSvc(nil, nil)
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "" {
		t.Fatalf("icon = %q", icon)
	}
}

func TestSuggestIcon_OneQuestion(t *testing.T) {
	d := picking(choice("house", 0.4))
	svc, _ := newSvc(d, nil)
	ctx := reqctx.WithLanguage(context.Background(), "de")
	if icon := suggest(t, svc, ctx, mortgage); icon != "house" {
		t.Fatalf("icon = %q", icon)
	}
	if d.count() != 1 || len(d.req.Questions) != 1 {
		t.Fatalf("calls = %d, questions = %d", d.count(), len(d.req.Questions))
	}
	for _, q := range d.req.Questions {
		if q.Type != ai.QuestionChoice || len(q.Criteria) != 255 {
			t.Fatalf("question = %s with %d options", q.Type, len(q.Criteria))
		}
	}
	st := sentState(t, d)
	if len(st.Items) != 1 || st.Items[0]["name"] != "Hypothek" || st.Items[0]["type"] != "expense" || st.Language != "de" || st.Timezone != "Europe/Zurich" {
		t.Fatalf("state = %+v", st)
	}

	// below the threshold there is no suggestion
	low := picking(choice("house", 0.09))
	svc, _ = newSvc(low, nil)
	if icon := suggest(t, svc, ctx, mortgage); icon != "" || low.count() != 1 {
		t.Fatalf("icon = %q, calls %d", icon, low.count())
	}
}

func TestSuggestIcon_SendsTheAccountCurrency(t *testing.T) {
	d := picking(choice("savings", 0.9))
	svc, _ := newSvc(d, nil)
	req := model.OnboardingSuggestIconRequest{Kind: "account", Name: "Tagesgeld", Currency: "eur"}
	if icon := suggest(t, svc, context.Background(), req); icon != "savings" {
		t.Fatalf("icon = %q", icon)
	}
	st := sentState(t, d)
	if len(st.Items) != 1 || st.Items[0]["currency"] != "EUR" || st.Items[0]["type"] != "" {
		t.Fatalf("state = %+v", st)
	}
	if _, ok := st.Items[0]["type"]; ok {
		t.Fatalf("an account carries a type: %+v", st)
	}
}

func TestSuggestIcon_UnusableAnswersSuggestNothing(t *testing.T) {
	for name, d := range map[string]*suggestDecider{
		"unknown icon": picking(choice("rocket_ship", 1)),
		"refusal":      picking(ai.Answer{Type: "refusal", Choice: "house", Confidence: 1}),
		"wrong type":   picking(ai.Answer{Type: ai.QuestionNoul, Choice: "house", Confidence: 1}),
		"no answer":    picking(ai.Answer{}),
		"error":        {reply: func(context.Context) (ai.Answer, error) { return ai.Answer{}, errors.New("down") }},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _ := newSvc(d, nil)
			if icon := suggest(t, svc, context.Background(), mortgage); icon != "" {
				t.Fatalf("icon = %q", icon)
			}
		})
	}
}

func TestSuggestIcon_GivesTheAIEightSeconds(t *testing.T) {
	var left time.Duration
	d := &suggestDecider{reply: func(ctx context.Context) (ai.Answer, error) {
		if dl, ok := ctx.Deadline(); ok {
			left = time.Until(dl)
		}
		return ai.Answer{}, context.DeadlineExceeded
	}}
	svc, _ := newSvc(d, nil)
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "" {
		t.Fatalf("icon = %q", icon)
	}
	if left <= 0 || left > 8*time.Second {
		t.Fatalf("time left = %v", left)
	}
}

func TestSuggestIcon_OverTheLimitSuggestsNothing(t *testing.T) {
	d := picking(choice("house", 1))
	svc, _ := newSvc(d, denyLimiter{})
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "" || d.count() != 0 {
		t.Fatalf("icon = %q, calls %d", icon, d.count())
	}
}

func TestSuggestIcon_OptedOutAsksNothingAndCountsNothing(t *testing.T) {
	d := picking(choice("house", 1))
	limiter := &countingLimiter{}
	svc := onboarding.NewService(&fakeBudgets{}, fakeAccounts{}, fakeTimezones{aiOff: true})
	svc.SetDecider(d, limiter)
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "" || d.count() != 0 || len(limiter.scopes) != 0 {
		t.Fatalf("icon %q, calls %d, counted %d", icon, d.count(), len(limiter.scopes))
	}
}

func TestSuggestIcon_IconsOffAsksNothingAndCountsNothing(t *testing.T) {
	d := picking(choice("house", 1))
	limiter := &countingLimiter{}
	svc := onboarding.NewService(&fakeBudgets{}, fakeAccounts{}, fakeTimezones{iconsOff: true})
	svc.SetDecider(d, limiter)
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "" || d.count() != 0 || len(limiter.scopes) != 0 {
		t.Fatalf("icon %q, calls %d, counted %d", icon, d.count(), len(limiter.scopes))
	}
}

func TestSuggestIcon_CachesPerUserNameAndLanguage(t *testing.T) {
	d := picking(choice("house", 1))
	limiter := &countingLimiter{}
	svc, _ := newSvc(d, limiter)
	ctx := reqctx.WithLanguage(context.Background(), "de")
	suggest(t, svc, ctx, mortgage)
	again := mortgage
	again.Name = "hypothek"
	if icon := suggest(t, svc, ctx, again); icon != "house" || d.count() != 1 || len(limiter.scopes) != 1 {
		t.Fatalf("icon %q, calls %d, counted %d", icon, d.count(), len(limiter.scopes))
	}
	// another language, kind, type or user asks again
	suggest(t, svc, reqctx.WithLanguage(context.Background(), "fr"), mortgage)
	income := mortgage
	income.Type = "income"
	suggest(t, svc, ctx, income)
	if _, err := svc.SuggestIcon(ctx, vo.MustParseId(theirs), mortgage); err != nil {
		t.Fatal(err)
	}
	if d.count() != 4 {
		t.Fatalf("calls = %d", d.count())
	}
}

func TestSuggestIcon_FailuresAreNotCached(t *testing.T) {
	fail := true
	d := &suggestDecider{reply: func(context.Context) (ai.Answer, error) {
		if fail {
			return ai.Answer{}, errors.New("down")
		}
		return choice("house", 1), nil
	}}
	svc, _ := newSvc(d, nil)
	suggest(t, svc, context.Background(), mortgage)
	fail = false
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "house" || d.count() != 2 {
		t.Fatalf("icon %q, calls %d", icon, d.count())
	}
}

func TestSuggestIcon_AClientGoneMidCallStillCachesTheAnswer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &suggestDecider{reply: func(callCtx context.Context) (ai.Answer, error) {
		cancel() // the client aborts while the provider is answering
		if err := callCtx.Err(); err != nil {
			return ai.Answer{}, err
		}
		if _, ok := callCtx.Deadline(); !ok {
			return ai.Answer{}, errors.New("no deadline")
		}
		return choice("house", 1), nil
	}}
	svc, _ := newSvc(d, nil)
	suggest(t, svc, ctx, mortgage)
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "house" || d.count() != 1 {
		t.Fatalf("icon %q, calls %d", icon, d.count())
	}
}

// Only a well-formed answer is cached, even one suggesting nothing: a refusal,
// another type or a missing answer is asked again next time.
func TestSuggestIcon_OnlyRealAnswersAreCached(t *testing.T) {
	for name, tc := range map[string]struct {
		d     *suggestDecider
		calls int
	}{
		"refusal":      {picking(ai.Answer{Type: "refusal", Choice: "house", Confidence: 1}), 2},
		"wrong type":   {picking(ai.Answer{Type: ai.QuestionNoul, Choice: "house", Confidence: 1}), 2},
		"empty answer": {picking(ai.Answer{}), 2},
		"missing":      {&suggestDecider{reply: nil}, 2},
		"low":          {picking(choice("house", 0.05)), 1},
		"unknown icon": {picking(choice("rocket_ship", 1)), 1},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _ := newSvc(tc.d, nil)
			for range 2 {
				if icon := suggest(t, svc, context.Background(), mortgage); icon != "" {
					t.Fatalf("icon = %q", icon)
				}
			}
			if n := tc.d.count(); n != tc.calls {
				t.Fatalf("calls = %d, want %d", n, tc.calls)
			}
		})
	}
}

// countingUsage counts how often the user's category icons are read.
type countingUsage struct {
	mu    sync.Mutex
	calls int
	icons []string
	err   error
}

func (u *countingUsage) UsedIcons(context.Context, vo.Id) ([]string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls++
	return u.icons, u.err
}

func (u *countingUsage) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls
}

func rated(choice string, probs map[string]float64) ai.Answer {
	return ai.Answer{Type: ai.QuestionChoice, Choice: choice, Confidence: probs[choice], Probabilities: probs}
}

func sentCriteria(t *testing.T, d *suggestDecider) map[string]string {
	t.Helper()
	if len(d.req.Questions) != 1 {
		t.Fatalf("questions = %d", len(d.req.Questions))
	}
	for _, q := range d.req.Questions {
		return q.Criteria
	}
	return nil
}

// A category's taken icons are the client's exclude list and the icons the
// user's categories show. The question still offers the whole AI list, so the
// probabilities keep their meaning against the threshold; a taken icon is
// skipped only in the answer.
func TestSuggestIcon_AsksOverTheWholeListSkipsTakenAfter(t *testing.T) {
	d := picking(rated("house", map[string]float64{"house": 0.5, "home": 0.3, "cottage": 0.15}))
	svc, _ := newSvc(d, nil)
	svc.SetIconUsage(fakeIconUsage{"home", "i"})
	req := mortgage
	req.Exclude = []string{"house", "rocket_ship", "house"}
	if icon := suggest(t, svc, context.Background(), req); icon != "cottage" {
		t.Fatalf("icon = %q", icon)
	}
	criteria := sentCriteria(t, d)
	if len(criteria) != 255 || criteria["house"] == "" || criteria["home"] == "" {
		t.Fatalf("criteria = %d options", len(criteria))
	}
}

// The model's choice may still be a taken icon: the next free icon it rates
// at or above the threshold is suggested instead.
func TestSuggestIcon_TakenChoiceFallsToTheNextFree(t *testing.T) {
	d := picking(rated("house", map[string]float64{"house": 0.8, "home": 0.15, "cottage": 0.05}))
	svc, _ := newSvc(d, nil)
	req := mortgage
	req.Exclude = []string{"house"}
	if icon := suggest(t, svc, context.Background(), req); icon != "home" {
		t.Fatalf("icon = %q", icon)
	}
}

func TestSuggestIcon_AllGoodIconsTaken(t *testing.T) {
	d := picking(rated("house", map[string]float64{"house": 0.85, "cottage": 0.09}))
	svc, _ := newSvc(d, nil)
	svc.SetIconUsage(fakeIconUsage{"house"})
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "" || d.count() != 1 {
		t.Fatalf("icon = %q, calls %d", icon, d.count())
	}
}

// The threshold applies to the probability of the choice, not to the reply's
// confidence, when the answer carries probabilities.
func TestSuggestIcon_ThresholdOnTheChoiceProbability(t *testing.T) {
	d := picking(ai.Answer{Type: ai.QuestionChoice, Choice: "house", Confidence: 0.9, Probabilities: map[string]float64{"house": 0.05}})
	svc, _ := newSvc(d, nil)
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "" {
		t.Fatalf("icon = %q", icon)
	}
}

func TestSuggestIcon_EverythingTakenAsksNothing(t *testing.T) {
	d := picking(choice("house", 1))
	limiter := &countingLimiter{}
	svc, _ := newSvc(d, limiter)
	req := mortgage
	req.Exclude = icons.AIChoices
	if icon := suggest(t, svc, context.Background(), req); icon != "" || d.count() != 0 || len(limiter.scopes) != 0 {
		t.Fatalf("icon = %q, calls %d, counted %d", icon, d.count(), len(limiter.scopes))
	}
}

// An envelope may share an icon with a category: only the client's exclude
// list (the budget's other envelopes) is taken, and only its name is sent.
func TestSuggestIcon_EnvelopeUsesClientExcludeOnly(t *testing.T) {
	d := picking(rated("home", map[string]float64{"home": 0.9}))
	usage := &countingUsage{icons: []string{"home"}}
	svc, _ := newSvc(d, nil)
	svc.SetIconUsage(usage)
	req := model.OnboardingSuggestIconRequest{Kind: "envelope", Name: " Housing ", Type: "expense", Currency: "EUR", Exclude: []string{"house"}}
	if icon := suggest(t, svc, context.Background(), req); icon != "home" {
		t.Fatalf("icon = %q", icon)
	}
	if usage.count() != 0 {
		t.Fatal("the user's category icons were read for an envelope")
	}
	if criteria := sentCriteria(t, d); len(criteria) != 255 {
		t.Fatalf("criteria = %d options", len(criteria))
	}
	st := sentState(t, d)
	if len(st.Items) != 1 || len(st.Items[0]) != 2 || st.Items[0]["name"] != "Housing" || st.Items[0]["key"] == "" {
		t.Fatalf("state = %+v", st)
	}
	for _, q := range d.req.Questions {
		if !strings.Contains(q.Instructions, "envelope") {
			t.Fatalf("instructions = %s", q.Instructions)
		}
	}
}

// Accounts may share icons: neither the exclude list nor the user's icons
// change what is offered, chosen or cached.
func TestSuggestIcon_AccountIgnoresExclude(t *testing.T) {
	d := picking(rated("credit_card", map[string]float64{"credit_card": 0.9}))
	usage := &countingUsage{icons: []string{"credit_card"}}
	svc, _ := newSvc(d, nil)
	svc.SetIconUsage(usage)
	req := model.OnboardingSuggestIconRequest{Kind: "account", Name: "Visa", Exclude: []string{"credit_card"}}
	if icon := suggest(t, svc, context.Background(), req); icon != "credit_card" {
		t.Fatalf("icon = %q", icon)
	}
	if len(sentCriteria(t, d)) != 255 || usage.count() != 0 {
		t.Fatalf("criteria = %d, usage reads %d", len(sentCriteria(t, d)), usage.count())
	}
	req.Exclude = nil
	if icon := suggest(t, svc, context.Background(), req); icon != "credit_card" || d.count() != 1 {
		t.Fatalf("icon = %q, calls %d", icon, d.count())
	}
}

// The cache holds the model's answer, not the pick: a changed taken set is
// applied to the cached answer on every read, so a cached answer never
// suggests an icon taken since and taking an icon asks the AI nothing again.
func TestSuggestIcon_CacheRespectsTaken(t *testing.T) {
	d := picking(rated("house", map[string]float64{"house": 0.9, "home": 0.2}))
	limiter := &countingLimiter{}
	usage := &countingUsage{}
	svc, _ := newSvc(d, limiter)
	svc.SetIconUsage(usage)
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "house" {
		t.Fatalf("icon = %q", icon)
	}
	excluded := mortgage
	excluded.Exclude = []string{"house"}
	if icon := suggest(t, svc, context.Background(), excluded); icon != "home" || d.count() != 1 {
		t.Fatalf("icon = %q, calls %d", icon, d.count())
	}
	usage.mu.Lock()
	usage.icons = []string{"house"}
	usage.mu.Unlock()
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "home" || d.count() != 1 {
		t.Fatalf("icon = %q, calls %d", icon, d.count())
	}
	excluded.Exclude = []string{"home"}
	if icon := suggest(t, svc, context.Background(), excluded); icon != "" || d.count() != 1 {
		t.Fatalf("icon = %q, calls %d", icon, d.count())
	}
	if len(limiter.scopes) != 1 {
		t.Fatalf("counted %d", len(limiter.scopes))
	}
}

// Many rows asking while their exclude lists change (every applied icon
// changes them) cost one AI call per name, not one per taken set.
func TestSuggestIcon_ChangingExcludesAskOncePerName(t *testing.T) {
	d := picking(rated("house", map[string]float64{"house": 0.05}))
	svc, _ := newSvc(d, nil)
	names := []string{"Rent", "Food", "Fun"}
	var exclude []string
	for _, icon := range []string{"", "car", "star", "coffee", "gift"} {
		if icon != "" {
			exclude = append(exclude, icon)
		}
		for _, n := range names {
			req := mortgage
			req.Name = n
			req.Exclude = slices.Clone(exclude)
			if got := suggest(t, svc, context.Background(), req); got != "" {
				t.Fatalf("icon = %q", got)
			}
		}
	}
	if d.count() != len(names) {
		t.Fatalf("calls = %d, want %d", d.count(), len(names))
	}
}

func TestSuggestIcon_UnreadableUsageSuggestsNothing(t *testing.T) {
	d := picking(choice("house", 1))
	svc, _ := newSvc(d, nil)
	svc.SetIconUsage(&countingUsage{err: errors.New("down")})
	if icon := suggest(t, svc, context.Background(), mortgage); icon != "" || d.count() != 0 {
		t.Fatalf("icon = %q, calls %d", icon, d.count())
	}
}

// An applied suggestion waits for a running icon review of the same user, so
// it reads the categories after the review's writes.
func TestApplySuggestedIcon_WaitsForTheUsersIconAssignment(t *testing.T) {
	svc, _, _, _ := newIconSvc(false)
	release := svc.LockCategoryIcons(vo.MustParseId(me))
	done := make(chan error, 1)
	go func() {
		_, err := svc.ApplySuggestedIcon(context.Background(), vo.MustParseId(me), model.OnboardingApplySuggestedIconRequest{CategoryId: cat1, Icon: "house", ExpectedIcon: model.ImportCategoryIcon})
		done <- err
	}()
	select {
	case <-done:
		t.Fatal("applied while the user's icon assignment was held")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never applied")
	}
}

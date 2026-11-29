package onboarding_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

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

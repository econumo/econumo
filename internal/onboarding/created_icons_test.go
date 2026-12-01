package onboarding_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/onboarding"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	env1    = "019a0000-0000-7000-8000-0000000000e1"
	env2    = "019a0000-0000-7000-8000-0000000000e2"
	env3    = "019a0000-0000-7000-8000-0000000000e3"
	budget1 = "019a0000-0000-7000-8000-0000000000b1"
)

// envelopeBudgets is a budget's envelopes; ReplaceEnvelopeIcon records each
// write and applies it, so a later read sees it.
type envelopeBudgets struct {
	onboarding.BudgetSteps
	mu   sync.Mutex
	rows []model.BudgetEnvelope
	done []replacement
}

func (b *envelopeBudgets) EnvelopeIcons(_ context.Context, _, budgetID vo.Id) ([]model.BudgetEnvelope, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []model.BudgetEnvelope
	for _, e := range b.rows {
		if e.BudgetID == budgetID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (b *envelopeBudgets) ReplaceEnvelopeIcon(_ context.Context, _, _, id vo.Id, from, to string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, e := range b.rows {
		if e.ID == id && e.Icon == from {
			b.rows[i].Icon = to
			b.done = append(b.done, replacement{id.String(), from, to})
			return true, nil
		}
	}
	return false, nil
}

func envelope(id, budget, name, icon string, archived bool) model.BudgetEnvelope {
	return model.BudgetEnvelope{ID: vo.MustParseId(id), BudgetID: vo.MustParseId(budget), Name: name, Icon: icon, IsArchived: archived}
}

func newCreatedSvc(users onboarding.UserFacts) (*onboarding.Service, *iconDecider, *countingLimiter, *recordingReplacer, *recordingReplacer, *envelopeBudgets) {
	dec, lim := &iconDecider{}, &countingLimiter{}
	cats, accts := &recordingReplacer{}, &recordingReplacer{}
	budgets := &envelopeBudgets{}
	svc := onboarding.NewService(&fakeBudgets{}, fakeAccounts{}, users)
	svc.SetDecider(dec, lim)
	svc.SetRunner(func(job func()) { job() })
	svc.SetSteps(onboarding.Steps{
		Categories: replacingCategories{iconCategories{rows: []model.CategoryResult{
			{Id: cat1, Name: "Food", Type: "expense", Icon: model.PlaceholderIcon},
			{Id: cat2, Name: "Rent", Type: "expense", Icon: model.PlaceholderIcon},
		}}, cats},
		Accounts: replacingAccounts{iconAccounts{rows: []model.OnboardingAccount{
			{ID: acct1, OwnerID: me, Name: "Visa", CurrencyCode: "EUR", Icon: model.PlaceholderIcon},
			{ID: acct2, OwnerID: me, Name: "Amex", CurrencyCode: "EUR", Icon: "credit_card"},
		}}, accts},
		Budgets: budgets,
	})
	return svc, dec, lim, cats, accts, budgets
}

func TestAssignCreatedIcons_CategoryGetsAFreeIcon(t *testing.T) {
	svc, dec, lim, cats, _, _ := newCreatedSvc(fakeTimezones{language: "fr"})
	svc.SetIconUsage(fakeIconUsage{model.PlaceholderIcon, model.PlaceholderIcon, "shopping_cart"})
	dec.answer = func(string) ai.Answer {
		return ai.Answer{Type: ai.QuestionChoice, Choice: "shopping_cart", Probabilities: map[string]float64{"shopping_cart": 0.7, "local_grocery_store": 0.3}}
	}
	// the creator's request (German, Tokyo) may not be the owner's: the owner's stored facts apply
	ctx := reqctx.WithExplicitLocation(reqctx.WithLanguage(context.Background(), "de"), time.FixedZone("Asia/Tokyo", 9*3600))
	svc.AssignCreatedIcons(ctx, vo.MustParseId(me), model.SuggestIconCategory, vo.Id{}, ids(cat1))

	reqs := dec.requests()
	if len(reqs) != 1 || strings.Join(reqs[0].asked(), ",") != "Food" || reqs[0].state.Language != "fr" || reqs[0].state.Timezone != "Europe/Zurich" {
		t.Fatalf("requests = %d, first state = %s", len(reqs), reqs[0].raw)
	}
	if want := []replacement{{cat1, model.PlaceholderIcon, "local_grocery_store"}}; !slices.Equal(cats.done, want) {
		t.Fatalf("category icons = %+v", cats.done)
	}
	if !slices.Equal(lim.scopes, []string{onboarding.RateScopeSuggestIcon}) {
		t.Fatalf("reservations = %v", lim.scopes)
	}
}

func TestAssignCreatedIcons_UnknownOwnerLanguageIsEnglish(t *testing.T) {
	svc, dec, _, _, _, _ := newCreatedSvc(fakeTimezones{})
	dec.answer = func(string) ai.Answer { return choice("restaurant", 0.9) }
	svc.AssignCreatedIcons(reqctx.WithLanguage(context.Background(), "de"), vo.MustParseId(me), model.SuggestIconCategory, vo.Id{}, ids(cat1))
	if reqs := dec.requests(); len(reqs) != 1 || reqs[0].state.Language != "en" {
		t.Fatalf("requests = %d, first state = %s", len(reqs), reqs[0].raw)
	}
}

func TestAssignCreatedIcons_AccountKeepsItsTopPick(t *testing.T) {
	svc, dec, _, _, accts, _ := newCreatedSvc(fakeTimezones{})
	dec.answer = func(string) ai.Answer {
		return ai.Answer{Type: ai.QuestionChoice, Choice: "credit_card", Confidence: 0.9, Probabilities: map[string]float64{"credit_card": 0.9}}
	}
	svc.AssignCreatedIcons(context.Background(), vo.MustParseId(me), model.SuggestIconAccount, vo.Id{}, ids(acct1, acct2))
	if want := []replacement{{acct1, model.PlaceholderIcon, "credit_card"}}; !slices.Equal(accts.done, want) {
		t.Fatalf("account icons = %+v (an account off the placeholder is never asked about)", accts.done)
	}
	if reqs := dec.requests(); len(reqs) != 1 || strings.Join(reqs[0].asked(), ",") != "Visa" {
		t.Fatalf("requests = %+v", reqs)
	}
}

// Envelopes avoid the icons of the budget's other live envelopes only.
func TestAssignCreatedIcons_EnvelopeAvoidsItsBudgetsIcons(t *testing.T) {
	svc, dec, _, _, _, budgets := newCreatedSvc(fakeTimezones{})
	otherBudget := "019a0000-0000-7000-8000-0000000000b2"
	budgets.rows = []model.BudgetEnvelope{
		envelope(env1, budget1, "Eating out", model.PlaceholderIcon, false),
		envelope(env2, budget1, "Restaurants", "restaurant", false),
		envelope(env3, budget1, "Old", "local_cafe", true),
		envelope("019a0000-0000-7000-8000-0000000000e4", otherBudget, "Dinner", "dinner_dining", false),
	}
	svc.SetIconUsage(fakeIconUsage{"local_cafe", "dinner_dining"})
	dec.answer = func(string) ai.Answer {
		return ai.Answer{Type: ai.QuestionChoice, Choice: "restaurant", Probabilities: map[string]float64{"restaurant": 0.5, "dinner_dining": 0.3, "local_cafe": 0.2}}
	}
	svc.AssignCreatedIcons(context.Background(), vo.MustParseId(me), model.SuggestIconEnvelope, vo.MustParseId(budget1), ids(env1))
	if want := []replacement{{env1, model.PlaceholderIcon, "dinner_dining"}}; !slices.Equal(budgets.done, want) {
		t.Fatalf("envelope icons = %+v", budgets.done)
	}
	if reqs := dec.requests(); len(reqs) != 1 || strings.Join(reqs[0].asked(), ",") != "Eating out" {
		t.Fatalf("requests = %+v", reqs)
	}
}

// Five envelopes created at once in one budget get five different icons.
func TestAssignCreatedIcons_EnvelopesCreatedTogetherStayDistinct(t *testing.T) {
	svc, dec, _, _, _, budgets := newCreatedSvc(fakeTimezones{})
	var created []string
	for i := range 5 {
		id := vo.NewId().String()
		created = append(created, id)
		budgets.rows = append(budgets.rows, envelope(id, budget1, "Food "+string(rune('A'+i)), model.PlaceholderIcon, false))
	}
	dec.answer = func(string) ai.Answer {
		return ai.Answer{Type: ai.QuestionChoice, Choice: "restaurant", Probabilities: map[string]float64{"restaurant": 0.3, "dinner_dining": 0.25, "local_cafe": 0.2, "fastfood": 0.15, "bakery_dining": 0.1}}
	}
	for _, id := range created {
		svc.AssignCreatedIcons(context.Background(), vo.MustParseId(me), model.SuggestIconEnvelope, vo.MustParseId(budget1), ids(id))
	}
	assertDistinct(t, budgets.done, 5)
}

func TestAssignCreatedIcons_GateClosedAsksNothing(t *testing.T) {
	for name, users := range map[string]onboarding.UserFacts{
		"icons off": fakeTimezones{iconsOff: true},
		"ai off":    fakeTimezones{aiOff: true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, dec, lim, cats, _, _ := newCreatedSvc(users)
			dec.answer = func(string) ai.Answer { return choice("restaurant", 0.9) }
			svc.AssignCreatedIcons(context.Background(), vo.MustParseId(me), model.SuggestIconCategory, vo.Id{}, ids(cat1))
			if len(dec.requests()) != 0 || len(lim.scopes) != 0 || len(cats.done) != 0 {
				t.Fatalf("calls %d, reservations %v, writes %v", len(dec.requests()), lim.scopes, cats.done)
			}
		})
	}
	t.Run("no decision model", func(t *testing.T) {
		svc := onboarding.NewService(&fakeBudgets{}, fakeAccounts{}, fakeTimezones{})
		svc.SetRunner(func(func()) { t.Fatal("a job started without a decision model") })
		svc.AssignCreatedIcons(context.Background(), vo.MustParseId(me), model.SuggestIconCategory, vo.Id{}, ids(cat1))
	})
}

// The gate is read again right before the call: turned off after the create,
// nothing is sent.
func TestAssignCreatedIcons_SwitchedOffBeforeTheCallSendsNothing(t *testing.T) {
	svc, dec, _, cats, _, _ := newCreatedSvc(&turnsOffAfter{n: 1})
	dec.answer = func(string) ai.Answer { return choice("restaurant", 0.9) }
	svc.AssignCreatedIcons(context.Background(), vo.MustParseId(me), model.SuggestIconCategory, vo.Id{}, ids(cat1))
	if len(dec.requests()) != 0 || len(cats.done) != 0 {
		t.Fatalf("calls %d, writes %v", len(dec.requests()), cats.done)
	}
}

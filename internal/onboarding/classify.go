package onboarding

import (
	"context"
	"strings"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/prompts"
)

type promptAccount struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Currency string `json:"currency"`
}

type promptFacts struct {
	Timezone string          `json:"timezone"`
	Language string          `json:"language"`
	Accounts []promptAccount `json:"accounts"`
}

// promptContext captures the request's language and timezone (the explicit
// header, else the stored one) before the request context goes away.
func (s *Service) promptContext(ctx context.Context, userID vo.Id) promptFacts {
	f := promptFacts{Language: reqctx.Language(ctx)}
	if reqctx.IsLocationExplicit(ctx) {
		f.Timezone = reqctx.Location(ctx).String()
	} else if s.users != nil {
		f.Timezone, _ = s.users.StoredTimezone(ctx, userID)
	}
	return f
}

// savingsThreshold is the lowest noul answer that marks an account savings.
const savingsThreshold = 0.5

var savingsCriteria = map[string]string{"true": "a savings account", "false": "an everyday account"}

// buildSavingsDecision asks one noul question per account in facts, over the
// facts themselves as the state.
func buildSavingsDecision(facts promptFacts) ai.DecisionRequest {
	questions := make(map[string]ai.Question, len(facts.Accounts))
	for _, a := range facts.Accounts {
		questions[a.Key] = ai.Question{
			Type:         ai.QuestionNoul,
			Instructions: strings.NewReplacer("{{key}}", a.Key, "{{name}}", a.Name, "{{currency}}", a.Currency).Replace(prompts.Savings),
			Criteria:     savingsCriteria,
		}
	}
	return ai.DecisionRequest{State: facts, Questions: questions}
}

// classify asks the AI which of the caller's own live accounts are savings and
// flags those in the budget. Accounts of other users and deleted ones are never
// sent. A refused, missing or unexpected answer leaves its account alone; the
// answers that arrived are applied even when part of the request failed.
func (s *Service) classify(ctx context.Context, userID, budgetID vo.Id, accountIDs []vo.Id, facts promptFacts) error {
	if s.decider == nil {
		return nil
	}
	accounts, err := s.accounts.AccountsByIDs(ctx, accountIDs)
	if err != nil {
		return err
	}
	keys := ai.NewKeys("a")
	var asked []vo.Id
	seen := map[string]bool{}
	for _, a := range accounts {
		if a.OwnerID != userID.String() || a.IsDeleted || seen[a.ID] {
			continue
		}
		id, perr := vo.ParseId(a.ID)
		if perr != nil {
			continue
		}
		seen[a.ID] = true
		facts.Accounts = append(facts.Accounts, promptAccount{Key: keys.Key(a.ID), Name: a.Name, Currency: a.CurrencyCode})
		asked = append(asked, id)
	}
	if len(facts.Accounts) == 0 {
		return nil
	}
	byKey := make(map[string]promptAccount, len(facts.Accounts))
	for _, a := range facts.Accounts {
		byKey[a.Key] = a
	}
	// The ai option is re-read before each part: an opt-out mid-request sends
	// no further part.
	stateFor := func(ctx context.Context, keys []string) (any, bool) {
		if !s.mayAsk(ctx, userID) {
			return nil, false
		}
		part := promptFacts{Timezone: facts.Timezone, Language: facts.Language, Accounts: make([]promptAccount, 0, len(keys))}
		for _, k := range keys {
			part.Accounts = append(part.Accounts, byKey[k])
		}
		return part, true
	}
	answers, askErr := ai.DecideAllParts(ctx, s.decider, userID.String(), buildSavingsDecision(facts), ai.MaxDecisionQuestions, stateFor)
	var picked []vo.Id
	for i, a := range facts.Accounts {
		if ans, ok := answers[a.Key]; ok && ans.Type == ai.QuestionNoul && ans.Noul >= savingsThreshold {
			picked = append(picked, asked[i])
		}
	}
	if len(picked) > 0 {
		if err := s.budgets.MarkSavingsMembers(ctx, userID, budgetID, picked); err != nil {
			return err
		}
	}
	return askErr
}

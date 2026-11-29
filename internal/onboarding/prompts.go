package onboarding

import (
	"strings"

	"github.com/econumo/econumo/icons"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/prompts"
)

// iconThreshold is the lowest confidence an icon answer is applied at: the
// confidence spreads across near-synonym icons, so even a right pick often
// scores well under 0.5.
const iconThreshold = 0.1

// iconQuestionsPerRequest keeps an icon request small: every question
// carries the whole described catalogue.
const iconQuestionsPerRequest = 25

// iconItem is one category (Type) or account (Currency) asked about.
type iconItem struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Currency string `json:"currency,omitempty"`
}

type iconState struct {
	Timezone string     `json:"timezone"`
	Language string     `json:"language"`
	Items    []iconItem `json:"items"`
}

// buildIconDecision asks one choice per item over the catalogue, each option
// with its description; kind (model.SuggestIconCategory or
// model.SuggestIconAccount) picks the instruction.
func buildIconDecision(facts promptFacts, items []iconItem, kind string) ai.DecisionRequest {
	instruction := prompts.CategoryIcons
	if kind == model.SuggestIconAccount {
		instruction = prompts.AccountIcons
	}
	questions := make(map[string]ai.Question, len(items))
	for _, it := range items {
		questions[it.Key] = ai.Question{
			Type:         ai.QuestionChoice,
			Instructions: strings.NewReplacer("{{key}}", it.Key, "{{name}}", it.Name).Replace(instruction),
			Criteria:     icons.Descriptions,
		}
	}
	return ai.DecisionRequest{State: iconState{Timezone: facts.Timezone, Language: facts.Language, Items: items}, Questions: questions}
}

// pickedIcon is the catalogue icon an answer chose at or above
// iconThreshold, or "" (a refusal, another type, a low confidence or a name
// outside the catalogue).
func pickedIcon(a ai.Answer) string {
	if a.Type != ai.QuestionChoice || a.Confidence < iconThreshold || !iconSet[a.Choice] {
		return ""
	}
	return a.Choice
}

var iconSet = func() map[string]bool {
	m := make(map[string]bool, len(icons.Names))
	for _, i := range icons.Names {
		m[i] = true
	}
	return m
}()

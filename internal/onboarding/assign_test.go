package onboarding

import (
	"maps"
	"testing"

	"github.com/econumo/econumo/internal/infra/ai"
)

func probs(choice string, p map[string]float64) ai.Answer {
	return ai.Answer{Type: ai.QuestionChoice, Choice: choice, Confidence: p[choice], Probabilities: p}
}

func assertAssigned(t *testing.T, got, want map[string]string) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Fatalf("assigned = %v, want %v", got, want)
	}
}

// Three items share a top pick: the most likely one keeps it and the others
// fall back to their own runners-up.
func TestAssignIcons_SameTopPick(t *testing.T) {
	answers := map[string]ai.Answer{
		"a1": probs("savings", map[string]float64{"savings": 0.9, "account_balance": 0.05, "wallet": 0.05}),
		"a2": probs("savings", map[string]float64{"savings": 0.95, "health_and_safety": 0.04, "umbrella": 0.01}),
		"a3": probs("savings", map[string]float64{"savings": 0.8, "trending_up": 0.15, "paid": 0.05}),
	}
	got := assignIcons([]string{"a1", "a2", "a3"}, map[string]ai.Answer{
		"a1": probs("savings", map[string]float64{"savings": 0.9, "account_balance": 0.12}),
		"a2": probs("savings", map[string]float64{"savings": 0.95, "health_and_safety": 0.2}),
		"a3": probs("savings", map[string]float64{"savings": 0.8, "trending_up": 0.15}),
	}, nil, iconThreshold)
	assertAssigned(t, got, map[string]string{"a1": "account_balance", "a2": "savings", "a3": "trending_up"})
	// Runners-up below the threshold leave the others on the placeholder.
	got = assignIcons([]string{"a1", "a2", "a3"}, answers, nil, iconThreshold)
	assertAssigned(t, got, map[string]string{"a2": "savings", "a3": "trending_up"})
}

func TestAssignIcons_TakenSkipped(t *testing.T) {
	got := assignIcons([]string{"c1", "c2"}, map[string]ai.Answer{
		"c1": probs("shopping_cart", map[string]float64{"shopping_cart": 0.7, "local_grocery_store": 0.3}),
		"c2": probs("restaurant", map[string]float64{"restaurant": 0.9}),
	}, map[string]bool{"shopping_cart": true, "restaurant": true}, iconThreshold)
	assertAssigned(t, got, map[string]string{"c1": "local_grocery_store"})
}

func TestAssignIcons_BelowThresholdKeepsPlaceholder(t *testing.T) {
	got := assignIcons([]string{"c1"}, map[string]ai.Answer{
		"c1": probs("home", map[string]float64{"home": 0.09}),
	}, nil, iconThreshold)
	assertAssigned(t, got, map[string]string{})
	got = assignIcons([]string{"c1"}, map[string]ai.Answer{
		"c1": probs("home", map[string]float64{"home": 0.1}),
	}, nil, iconThreshold)
	assertAssigned(t, got, map[string]string{"c1": "home"})
}

// Without probabilities the choice at its confidence is the only candidate.
func TestAssignIcons_NoProbabilitiesUsesChoice(t *testing.T) {
	got := assignIcons([]string{"c1", "c2", "c3"}, map[string]ai.Answer{
		"c1": {Type: ai.QuestionChoice, Choice: "home", Confidence: 0.5},
		"c2": {Type: ai.QuestionChoice, Choice: "home", Confidence: 0.6},
		"c3": {Type: ai.QuestionChoice, Choice: "pets", Confidence: 0.05},
	}, nil, iconThreshold)
	assertAssigned(t, got, map[string]string{"c2": "home"})
}

// A refusal, another answer type, an icon outside the AI choices (the
// placeholder included) and a key nobody asked about assign nothing.
func TestAssignIcons_RefusedAndUnknownIgnored(t *testing.T) {
	got := assignIcons([]string{"c1", "c2", "c3", "c4"}, map[string]ai.Answer{
		"c1": {Type: "refusal", Choice: "home", Confidence: 1, Probabilities: map[string]float64{"home": 1}},
		"c2": {Type: ai.QuestionNoul, Choice: "pets", Confidence: 1},
		"c3": probs("rocket_ship", map[string]float64{"rocket_ship": 0.6, "radio_button_unchecked": 0.3, "cake": 0.1}),
		"c4": probs("radio_button_unchecked", map[string]float64{"radio_button_unchecked": 1}),
		"c9": probs("flight", map[string]float64{"flight": 1}),
	}, nil, iconThreshold)
	assertAssigned(t, got, map[string]string{"c3": "cake"})
}

// Equal probabilities go to the item earlier in the review, then to the
// icon first by name.
func TestAssignIcons_TieOrder(t *testing.T) {
	got := assignIcons([]string{"c2", "c1"}, map[string]ai.Answer{
		"c1": probs("home", map[string]float64{"home": 0.5, "house": 0.5}),
		"c2": probs("home", map[string]float64{"home": 0.5, "apartment": 0.4}),
	}, nil, iconThreshold)
	assertAssigned(t, got, map[string]string{"c2": "home", "c1": "house"})
	got = assignIcons([]string{"c1"}, map[string]ai.Answer{
		"c1": probs("house", map[string]float64{"house": 0.5, "home": 0.5}),
	}, nil, iconThreshold)
	assertAssigned(t, got, map[string]string{"c1": "home"})
}

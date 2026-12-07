package onboarding

import (
	"testing"

	"github.com/econumo/econumo/internal/infra/ai"
)

func TestIconCache_EvictsTheLeastRecentlyUsed(t *testing.T) {
	c := newIconCache(2)
	c.put("a", ai.Answer{Choice: "home"})
	c.put("b", ai.Answer{})
	if _, ok := c.get("a"); !ok {
		t.Fatal("a missing")
	}
	c.put("c", ai.Answer{Choice: "star"})
	if _, ok := c.get("b"); ok {
		t.Fatal("b should have been evicted")
	}
	if a, ok := c.get("a"); !ok || a.Choice != "home" {
		t.Fatalf("a = %+v %v", a, ok)
	}
	if a, ok := c.get("c"); !ok || a.Choice != "star" {
		t.Fatalf("c = %+v %v", a, ok)
	}
}

func TestPrunedAnswer_KeepsOnlyEntriesAtTheThresholdAndTheChoice(t *testing.T) {
	in := ai.Answer{Type: ai.QuestionChoice, Choice: "home", Confidence: 0.5, Probabilities: map[string]float64{
		"home": 0.5, "star": iconThreshold, "car": iconThreshold - 0.01, "bus": 0.01,
	}}
	got := prunedAnswer(in)
	if len(got.Probabilities) != 2 || got.Probabilities["home"] != 0.5 || got.Probabilities["star"] != iconThreshold {
		t.Fatalf("probabilities = %v", got.Probabilities)
	}
	if got.Choice != "home" || got.Confidence != 0.5 {
		t.Fatalf("answer = %+v", got)
	}
	if len(in.Probabilities) != 4 {
		t.Fatalf("input mutated: %v", in.Probabilities)
	}
}

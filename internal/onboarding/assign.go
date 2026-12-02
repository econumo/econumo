package onboarding

import (
	"cmp"
	"slices"

	"github.com/econumo/econumo/internal/infra/ai"
)

// assignIcons gives the items of one review distinct icons. Every answered
// choice item offers each AI icon it rates at or above threshold that is not
// taken (its probabilities, or its choice at its confidence when the answer
// has none); the most likely pairs are assigned first, an item and an icon at
// most once each. Ties go to the item earlier in order, then to the icon
// first by name. An item left out keeps its icon.
func assignIcons(order []string, answers map[string]ai.Answer, taken map[string]bool, threshold float64) map[string]string {
	type candidate struct {
		pos  int
		key  string
		icon string
		p    float64
	}
	var cands []candidate
	for pos, key := range order {
		a, ok := answers[key]
		if !ok || a.Type != ai.QuestionChoice {
			continue
		}
		options := a.Probabilities
		if len(options) == 0 {
			options = map[string]float64{a.Choice: a.Confidence}
		}
		for icon, p := range options {
			if iconSet[icon] && !taken[icon] && p >= threshold {
				cands = append(cands, candidate{pos: pos, key: key, icon: icon, p: p})
			}
		}
	}
	slices.SortFunc(cands, func(x, y candidate) int {
		return cmp.Or(cmp.Compare(y.p, x.p), cmp.Compare(x.pos, y.pos), cmp.Compare(x.icon, y.icon))
	})
	out := map[string]string{}
	used := map[string]bool{}
	for _, c := range cands {
		if _, done := out[c.key]; done || used[c.icon] {
			continue
		}
		out[c.key] = c.icon
		used[c.icon] = true
	}
	return out
}

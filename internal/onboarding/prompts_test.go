package onboarding

import (
	"encoding/json"
	"maps"
	"regexp"
	"strings"
	"testing"

	"github.com/econumo/econumo/icons"
	"github.com/econumo/econumo/internal/infra/ai"
)

// The icon decision asks one choice per item over the whole catalogue, each
// option described, and carries only the allowlist: the state holds the
// timezone, the language and each item's key, name and type (categories) or
// currency (accounts); the questions name only the item's key and name.
func TestBuildIconDecision_UsesCatalogue(t *testing.T) {
	uuid := regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	facts := promptFacts{Timezone: "Europe/Zurich", Language: "de"}
	for _, tc := range []struct {
		kind, itemKeys string
		items          []iconItem
	}{
		{"category", "key,name,type", []iconItem{{Key: "c1", Name: "Lebensmittel", Type: "expense"}, {Key: "c2", Name: "Bonus {{name}}", Type: "income"}}},
		{"account", "currency,key,name", []iconItem{{Key: "a1", Name: "Visa", Currency: "EUR"}, {Key: "a2", Name: "Tagesgeld", Currency: "CHF"}}},
		{"envelope", "key,name", []iconItem{{Key: "e1", Name: "Wohnen"}}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			req := buildIconDecision(facts, tc.items, tc.kind, nil)
			raw, err := json.Marshal(req.State)
			if err != nil {
				t.Fatal(err)
			}
			if uuid.Match(raw) {
				t.Fatalf("state carries an id: %s", raw)
			}
			var state map[string]json.RawMessage
			if err := json.Unmarshal(raw, &state); err != nil {
				t.Fatal(err)
			}
			if got := sortedKeys(state); got != "items,language,timezone" {
				t.Fatalf("state keys = %s", got)
			}
			var items []map[string]json.RawMessage
			if err := json.Unmarshal(state["items"], &items); err != nil || len(items) != len(tc.items) {
				t.Fatalf("items = %s", state["items"])
			}
			for _, it := range items {
				if got := sortedKeys(it); got != tc.itemKeys {
					t.Fatalf("item keys = %s", got)
				}
			}
			if len(req.Questions) != len(tc.items) {
				t.Fatalf("questions = %d", len(req.Questions))
			}
			for _, it := range tc.items {
				q, ok := req.Questions[it.Key]
				if !ok {
					t.Fatalf("no question for %s", it.Key)
				}
				if q.Type != ai.QuestionChoice {
					t.Fatalf("%s type = %q", it.Key, q.Type)
				}
				if len(q.Criteria) != 255 || len(icons.AIChoices) != 255 || !maps.Equal(q.Criteria, icons.Descriptions) || q.Criteria[icons.Placeholder] != "" {
					t.Fatalf("%s criteria: %d options, want the 255 described catalogue icons", it.Key, len(q.Criteria))
				}
				if !strings.Contains(q.Instructions, it.Key) || !strings.Contains(q.Instructions, `"`+it.Name+`"`) {
					t.Fatalf("%s instructions = %s", it.Key, q.Instructions)
				}
				if strings.Contains(strings.ReplaceAll(q.Instructions, it.Name, ""), "{{") || uuid.MatchString(q.Instructions) {
					t.Fatalf("%s instructions = %s", it.Key, q.Instructions)
				}
			}
		})
	}
	// an account named in a single suggestion without a currency sends none
	req := buildIconDecision(facts, []iconItem{{Key: "a1", Name: "Revolut"}}, "account", nil)
	if raw, _ := json.Marshal(req.State); strings.Contains(string(raw), "currency") || strings.Contains(string(raw), "type") {
		t.Fatalf("state = %s", raw)
	}
}

// Taken icons are left out of the options; the shared descriptions stay whole.
func TestBuildIconDecision_LeavesOutTaken(t *testing.T) {
	req := buildIconDecision(promptFacts{}, []iconItem{{Key: "c1", Name: "Rent"}}, "category", map[string]bool{"house": true, "home": true, "rocket_ship": true})
	q := req.Questions["c1"]
	if len(q.Criteria) != 253 || q.Criteria["house"] != "" || q.Criteria["home"] != "" || q.Criteria["cottage"] == "" {
		t.Fatalf("criteria: %d options", len(q.Criteria))
	}
	if len(icons.Descriptions) != 255 || icons.Descriptions["house"] == "" {
		t.Fatal("the shared descriptions changed")
	}
	instr := map[string]string{}
	for _, kind := range []string{"category", "account", "envelope"} {
		instr[kind] = buildIconDecision(promptFacts{}, []iconItem{{Key: "k1", Name: "x"}}, kind, nil).Questions["k1"].Instructions
	}
	if instr["category"] == instr["envelope"] || instr["account"] == instr["envelope"] || !strings.Contains(instr["envelope"], "envelope") {
		t.Fatalf("instructions = %v", instr)
	}
}

func TestPickedIcon(t *testing.T) {
	for _, tc := range []struct {
		a    ai.Answer
		want string
	}{
		{ai.Answer{Type: ai.QuestionChoice, Choice: "home", Confidence: 0.1}, "home"},
		{ai.Answer{Type: ai.QuestionChoice, Choice: "home", Confidence: 0.09}, ""},
		{ai.Answer{Type: "refusal", Choice: "home", Confidence: 1}, ""},
		{ai.Answer{Type: ai.QuestionNoul, Choice: "home", Confidence: 1}, ""},
		{ai.Answer{Type: ai.QuestionChoice, Choice: "rocket_ship", Confidence: 1}, ""},
		{ai.Answer{Type: ai.QuestionChoice, Choice: icons.Placeholder, Confidence: 1}, ""},
		{ai.Answer{}, ""},
	} {
		if got := pickedIcon(tc.a); got != tc.want {
			t.Fatalf("pickedIcon(%+v) = %q, want %q", tc.a, got, tc.want)
		}
	}
}

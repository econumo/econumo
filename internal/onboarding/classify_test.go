package onboarding

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/shared/vo"
)

func sortedKeys(m map[string]json.RawMessage) string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// The savings decision carries only the allowlist: the state holds exactly the
// timezone, the language and each account's key, name and currency, and the
// questions only the key, name and currency of the account they ask about.
func TestBuildSavingsDecision_Keys(t *testing.T) {
	facts := promptFacts{Timezone: "Europe/Zurich", Language: "de", Accounts: []promptAccount{
		{Key: "a1", Name: "Wallet", Currency: "EUR"},
		{Key: "a2", Name: "Tagesgeld {{currency}}", Currency: "CHF"},
	}}
	req := buildSavingsDecision(facts)

	raw, err := json.Marshal(req.State)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	if got := sortedKeys(state); got != "accounts,language,timezone" {
		t.Fatalf("state keys = %s", got)
	}
	var accounts []map[string]json.RawMessage
	if err := json.Unmarshal(state["accounts"], &accounts); err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 {
		t.Fatalf("accounts = %s", state["accounts"])
	}
	for _, a := range accounts {
		if got := sortedKeys(a); got != "currency,key,name" {
			t.Fatalf("account keys = %s", got)
		}
	}

	if len(req.Questions) != 2 {
		t.Fatalf("questions = %+v", req.Questions)
	}
	uuid := regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	for _, a := range facts.Accounts {
		q, ok := req.Questions[a.Key]
		if !ok {
			t.Fatalf("no question for %s", a.Key)
		}
		if q.Type != ai.QuestionNoul {
			t.Fatalf("%s type = %q", a.Key, q.Type)
		}
		if q.Criteria["true"] != "a savings account" || q.Criteria["false"] != "an everyday account" || len(q.Criteria) != 2 {
			t.Fatalf("%s criteria = %v", a.Key, q.Criteria)
		}
		if !strings.Contains(q.Instructions, a.Key) || !strings.Contains(q.Instructions, `"`+a.Name+`"`) || !strings.Contains(q.Instructions, a.Currency) {
			t.Fatalf("%s instructions = %s", a.Key, q.Instructions)
		}
		if strings.Contains(q.Instructions, "{{key}}") || strings.Contains(q.Instructions, "{{name}}") || uuid.MatchString(q.Instructions) {
			t.Fatalf("%s instructions = %s", a.Key, q.Instructions)
		}
	}
	if strings.Contains(req.Questions["a2"].Instructions, `"Tagesgeld CHF"`) {
		t.Fatal("a placeholder inside a name was expanded")
	}
}

func TestClassify_NilDeciderReturnsNil(t *testing.T) {
	svc := &Service{}
	if err := svc.classify(context.Background(), vo.NewId(), vo.NewId(), []vo.Id{vo.NewId()}, promptFacts{}); err != nil {
		t.Fatal(err)
	}
}

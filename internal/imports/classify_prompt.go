package imports

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/prompts"
)

// the category feature's name length, so a proposed new category can be created
const (
	minCategoryName = 3
	maxCategoryName = 64
)

// classifyMerchant is one merchant text of a file import, asked about once per
// (text, type) under an opaque key ("m1", "m2", ...).
type classifyMerchant struct{ Key, Text string }

type classifyAnswer struct {
	CategoryID  string
	NewCategory string
	Merchants   []string
	WellKnown   bool
}

var classifySchema = &ai.Schema{Name: "import_file_classify", JSON: json.RawMessage(`{"type":"object","properties":{"type":{"type":"string","enum":["expense","income"]},"rows":{"type":"array","items":{"type":"object","properties":{` +
	`"key":{"type":"string"},"categoryKey":{"type":["string","null"]},"newCategory":{"type":["string","null"]},"merchants":{"type":"array","items":{"type":"string"}},"wellKnown":{"type":"boolean"}},` +
	`"required":["key","categoryKey","newCategory","merchants","wellKnown"],"additionalProperties":false}}},"required":["type","rows"],"additionalProperties":false}`)}

// buildClassifyPrompt asks about the merchants of one type: the active
// categories of that type under short keys (c1, c2, ...), then the new names
// earlier batches of the request coined for that type (n1, n2, ...), so a
// later batch reuses them instead of coining a near twin. A merchant carries
// only its sanitized text; whether new categories may be proposed is stated in
// the system prompt, since the payload is the allowlist.
func buildClassifyPrompt(merchants []classifyMerchant, income bool, categories []model.ImportNamed, coined []string, allowNew bool, language string) (system, user string, keys *ai.Keys) {
	type named struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	type promptRow struct {
		Key  string `json:"key"`
		Text string `json:"text"`
	}
	typ := model.TransactionTypeExpense
	if income {
		typ = model.TransactionTypeIncome
	}
	payload := struct {
		Language   string      `json:"language"`
		Type       string      `json:"type"`
		Categories []named     `json:"categories"`
		Rows       []promptRow `json:"rows"`
	}{Language: language, Type: typ.Alias(), Categories: []named{}, Rows: []promptRow{}}
	keys = ai.NewKeys("c")
	for _, c := range categories {
		if c.Income == income && !c.Archived {
			payload.Categories = append(payload.Categories, named{Key: keys.Key(c.ID), Name: c.Name})
		}
	}
	for i, name := range coined {
		payload.Categories = append(payload.Categories, named{Key: coinedKey(i), Name: name})
	}
	for _, m := range merchants {
		payload.Rows = append(payload.Rows, promptRow{Key: m.Key, Text: m.Text})
	}
	b, _ := json.Marshal(payload)
	mode := "not allowed"
	if allowNew {
		mode = "allowed"
	}
	return strings.ReplaceAll(prompts.ClassifyFile, "{{newCategories}}", mode), string(b), keys
}

func coinedKey(i int) string { return "n" + strconv.Itoa(i+1) }

// parseClassifyReply keys the answers by merchant key; a repeated key keeps its
// first row. An existing category wins over a new name; a coined name's key
// (buildClassifyPrompt) answers that name as the row's new category. A
// category key the request never issued is counted and drops the row's
// category entirely, as the model misread the list. A new name is kept only
// when allowed and the category feature would take it.
func parseClassifyReply(reply string, keys *ai.Keys, coined []string, allowNew bool) (map[string]classifyAnswer, int, error) {
	var out struct {
		Rows []struct {
			Key         string   `json:"key"`
			CategoryKey string   `json:"categoryKey"`
			NewCategory string   `json:"newCategory"`
			Merchants   []string `json:"merchants"`
			WellKnown   bool     `json:"wellKnown"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(replyJSON(reply), &out); err != nil || out.Rows == nil {
		return nil, 0, replyError{}
	}
	answers := make(map[string]classifyAnswer, len(out.Rows))
	unknown := 0
	for _, r := range out.Rows {
		k := strings.TrimSpace(r.Key)
		if _, seen := answers[k]; seen || k == "" {
			continue
		}
		a := classifyAnswer{Merchants: cleanMerchants(r.Merchants), WellKnown: r.WellKnown}
		if strings.TrimSpace(r.CategoryKey) != "" {
			if id, ok := keys.ID(r.CategoryKey); ok {
				a.CategoryID = id
			} else if name, ok := coinedName(r.CategoryKey, coined); ok && allowNew {
				a.NewCategory = name
			} else {
				unknown++
			}
		} else if allowNew {
			name := strings.Join(strings.Fields(r.NewCategory), " ")
			if n := len([]rune(name)); n >= minCategoryName && n <= maxCategoryName {
				a.NewCategory = name
			}
		}
		answers[k] = a
	}
	return answers, unknown, nil
}

func coinedName(key string, coined []string) (string, bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	for i, name := range coined {
		if coinedKey(i) == k {
			return name, true
		}
	}
	return "", false
}

// filePayeeItem is one merchant with payee candidates; Key is its merchant key,
// which is also its question id.
type filePayeeItem struct {
	Key        string
	Text       string
	Merchants  []string
	Candidates []model.ImportNamed
}

type filePayeeState struct {
	Language string `json:"language"`
}

// buildFilePayeeDecision is buildPayeeDecision for file merchants: one choice
// per item with candidates, payees under keys (p1, p2, ...) unique within the
// request, plus "none". The state carries no timezone: a file import sends
// none to the AI.
func buildFilePayeeDecision(items []filePayeeItem, language string) (ai.DecisionRequest, *ai.Keys) {
	keys := ai.NewKeys("p")
	questions := map[string]ai.Question{}
	for _, it := range items {
		if len(it.Candidates) == 0 {
			continue
		}
		criteria := make(map[string]string, len(it.Candidates)+1)
		for _, c := range it.Candidates {
			criteria[keys.Key(c.ID)] = c.Name
		}
		criteria[payeeNone] = "none of these is the same merchant"
		text := strconv.Quote(it.Text)
		merchants := make([]string, 0, len(it.Merchants))
		for _, m := range it.Merchants {
			merchants = append(merchants, strconv.Quote(m))
		}
		if len(merchants) == 0 {
			merchants = []string{text}
		}
		questions[it.Key] = ai.Question{
			Type:         ai.QuestionChoice,
			Instructions: strings.NewReplacer("{{payee}}", text, "{{merchants}}", strings.Join(merchants, ", ")).Replace(prompts.Payee),
			Criteria:     criteria,
		}
	}
	return ai.DecisionRequest{State: filePayeeState{Language: language}, Questions: questions}, keys
}

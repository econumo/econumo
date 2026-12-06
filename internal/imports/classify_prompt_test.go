package imports

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func cCategories() (food, taxi, salary, archived model.ImportNamed) {
	food = model.ImportNamed{ID: vo.NewId().String(), Name: "Food"}
	taxi = model.ImportNamed{ID: vo.NewId().String(), Name: "Taxi"}
	salary = model.ImportNamed{ID: vo.NewId().String(), Name: "Salary", Income: true}
	archived = model.ImportNamed{ID: vo.NewId().String(), Name: "Old stuff", Archived: true}
	return
}

func TestBuildClassifyPrompt_ExactKeys(t *testing.T) {
	food, taxi, salary, archived := cCategories()
	merchants := []classifyMerchant{{Key: "m1", Text: "COFFEE ROASTERS NYC"}, {Key: "m2", Text: "UBER TRIP"}}
	sys, user, keys := buildClassifyPrompt(merchants, false, []model.ImportNamed{food, taxi, salary, archived}, nil, true, "en")
	require.NotEmpty(t, sys)
	require.Equal(t, keySet("language", "type", "categories", "categories[].key", "categories[].name",
		"rows", "rows[].key", "rows[].text"), jsonKeyPaths(t, user))
	require.False(t, uuidPattern.MatchString(user))
	var p struct {
		Language   string
		Type       string
		Categories []map[string]string
		Rows       []map[string]string
	}
	require.NoError(t, json.Unmarshal([]byte(user), &p))
	require.Equal(t, "en", p.Language)
	require.Equal(t, []map[string]string{{"key": "c1", "name": "Food"}, {"key": "c2", "name": "Taxi"}}, p.Categories)
	require.Equal(t, []map[string]string{{"key": "m1", "text": "COFFEE ROASTERS NYC"}, {"key": "m2", "text": "UBER TRIP"}}, p.Rows)
	id, ok := keys.ID("c2")
	require.True(t, ok)
	require.Equal(t, taxi.ID, id)

	_, user, _ = buildClassifyPrompt(merchants, false, nil, nil, true, "ru")
	require.True(t, strings.Contains(user, `"categories":[]`))
	require.Equal(t, keySet("language", "type", "categories", "rows", "rows[].key", "rows[].text"), jsonKeyPaths(t, user))
}

func TestBuildClassifyPrompt_TypeStated(t *testing.T) {
	food, taxi, salary, _ := cCategories()
	all := []model.ImportNamed{food, taxi, salary}
	merchants := []classifyMerchant{{Key: "m1", Text: "ACME PAYROLL"}}

	_, user, _ := buildClassifyPrompt(merchants, true, all, nil, false, "en")
	require.True(t, strings.Contains(user, `"type":"income"`))
	require.True(t, strings.Contains(user, "Salary"))
	require.False(t, strings.Contains(user, "Food"))
	require.False(t, strings.Contains(user, "Taxi"))

	_, user, _ = buildClassifyPrompt(merchants, false, all, nil, false, "en")
	require.True(t, strings.Contains(user, `"type":"expense"`))
	require.False(t, strings.Contains(user, "Salary"))
}

func TestBuildClassifyPrompt_NoNewWhenDisallowed(t *testing.T) {
	food, _, _, _ := cCategories()
	merchants := []classifyMerchant{{Key: "m1", Text: "SHELL"}}
	off, _, _ := buildClassifyPrompt(merchants, false, []model.ImportNamed{food}, nil, false, "en")
	on, _, _ := buildClassifyPrompt(merchants, false, []model.ImportNamed{food}, nil, true, "en")
	require.True(t, strings.Contains(off, "New categories in this request: not allowed."))
	require.True(t, strings.Contains(on, "New categories in this request: allowed."))
	require.False(t, strings.Contains(off, "{{"))
	require.False(t, strings.Contains(on, "{{"))
	require.False(t, off == on)
}

func TestBuildClassifyPrompt_SchemaFitsStructuredOutputs(t *testing.T) {
	require.NoError(t, classifySchema.Check())
}

func TestParseClassifyReply(t *testing.T) {
	food, taxi, _, _ := cCategories()
	_, _, keys := buildClassifyPrompt(nil, false, []model.ImportNamed{food, taxi}, nil, true, "en")

	reply := "```json\n" + `{"type":"expense","rows":[` +
		`{"key":"m1","categoryKey":"C1 ","newCategory":null,"merchants":[" Starbucks ","starbucks",""],"wellKnown":true},` +
		`{"key":"m1","categoryKey":"c2","newCategory":null,"merchants":[],"wellKnown":false},` +
		`{"key":"m2","categoryKey":"c9","newCategory":"Health","merchants":null,"wellKnown":false},` +
		`{"key":"m3","categoryKey":null,"newCategory":"  Health   care ","merchants":["Clinic"],"wellKnown":false},` +
		`{"key":"m4","categoryKey":"c2","newCategory":"Taxis","merchants":["Uber"],"wellKnown":true},` +
		`{"key":"m5","categoryKey":null,"newCategory":"Ab","merchants":[],"wellKnown":false},` +
		`{"key":"m6","categoryKey":null,"newCategory":"Дом","merchants":[],"wellKnown":false},` +
		`{"key":"m7","categoryKey":null,"newCategory":"Ед","merchants":[],"wellKnown":false},` +
		`{"key":"m8","categoryKey":null,"newCategory":"` + strings.Repeat("x", 65) + `","merchants":[],"wellKnown":false},` +
		`{"key":"m9","categoryKey":null,"newCategory":"` + strings.Repeat("я", 64) + `","merchants":[],"wellKnown":false},` +
		`{"key":"  ","categoryKey":"c1","newCategory":null,"merchants":[],"wellKnown":false}` +
		"]}\n```"
	answers, unknown, err := parseClassifyReply(reply, keys, nil, true)
	require.NoError(t, err)
	require.Equal(t, 1, unknown)
	require.Equal(t, map[string]classifyAnswer{
		"m1": {CategoryID: food.ID, Merchants: []string{"Starbucks"}, WellKnown: true},
		"m2": {},
		"m3": {NewCategory: "Health care", Merchants: []string{"Clinic"}},
		"m4": {CategoryID: taxi.ID, Merchants: []string{"Uber"}, WellKnown: true},
		"m5": {},
		"m6": {NewCategory: "Дом"},
		"m7": {},
		"m8": {},
		"m9": {NewCategory: strings.Repeat("я", 64)},
	}, answers)

	answers, unknown, err = parseClassifyReply(reply, keys, nil, false)
	require.NoError(t, err)
	require.Equal(t, 1, unknown)
	require.Equal(t, classifyAnswer{Merchants: []string{"Clinic"}}, answers["m3"])
	require.Equal(t, classifyAnswer{}, answers["m6"])

	answers, _, err = parseClassifyReply(`{"type":"income","rows":[]}`, keys, nil, true)
	require.NoError(t, err)
	require.Empty(t, answers)

	for _, bad := range []string{"", "not json", `{"type":"expense"}`, `{"rows":"x"}`} {
		_, _, err = parseClassifyReply(bad, keys, nil, true)
		require.Error(t, err)
	}
}

func TestClassifyPrompt_CoinedNames(t *testing.T) {
	food, _, _, _ := cCategories()
	merchants := []classifyMerchant{{Key: "m101", Text: "CVS"}}
	_, user, keys := buildClassifyPrompt(merchants, false, []model.ImportNamed{food}, []string{"Health", "Travel"}, true, "en")
	require.Equal(t, keySet("language", "type", "categories", "categories[].key", "categories[].name",
		"rows", "rows[].key", "rows[].text"), jsonKeyPaths(t, user))
	require.True(t, strings.Contains(user, `{"key":"c1","name":"Food"},{"key":"n1","name":"Health"},{"key":"n2","name":"Travel"}`))

	reply := `{"type":"expense","rows":[{"key":"m101","categoryKey":" N2","newCategory":null,"merchants":[],"wellKnown":false},` +
		`{"key":"m102","categoryKey":"n3","newCategory":null,"merchants":[],"wellKnown":false}]}`
	answers, unknown, err := parseClassifyReply(reply, keys, []string{"Health", "Travel"}, true)
	require.NoError(t, err)
	require.Equal(t, 1, unknown)
	require.Equal(t, "Travel", answers["m101"].NewCategory)
	require.Equal(t, classifyAnswer{}, answers["m102"])

	answers, unknown, err = parseClassifyReply(reply, keys, []string{"Health", "Travel"}, false)
	require.NoError(t, err)
	require.Equal(t, 2, unknown)
	require.Equal(t, classifyAnswer{}, answers["m101"])
}

func TestBuildFilePayeeDecision_State(t *testing.T) {
	bb, philz := namedList("Blue Bottle Coffee")[0], namedList("Philz")[0]
	items := []filePayeeItem{
		{Key: "m1", Text: "BLUE BOTTLE SF", Merchants: []string{"Blue Bottle", "Blue Bottle Coffee"}, Candidates: []model.ImportNamed{bb, philz}},
		{Key: "m2", Text: "ZOO MARKET", Candidates: []model.ImportNamed{bb}},
		{Key: "m3", Text: "NO CANDIDATES"},
	}
	req, keys := buildFilePayeeDecision(items, "en")

	state, err := json.Marshal(req.State)
	require.NoError(t, err)
	require.Equal(t, `{"language":"en"}`, string(state))

	require.Len(t, req.Questions, 2)
	q1, q2 := req.Questions["m1"], req.Questions["m2"]
	require.Equal(t, ai.QuestionChoice, q1.Type)
	require.Equal(t, map[string]string{"p1": "Blue Bottle Coffee", "p2": "Philz", "none": "none of these is the same merchant"}, q1.Criteria)
	require.Equal(t, map[string]string{"p1": "Blue Bottle Coffee", "none": "none of these is the same merchant"}, q2.Criteria)
	require.True(t, strings.Contains(q1.Instructions, `"BLUE BOTTLE SF"`))
	require.True(t, strings.Contains(q1.Instructions, `"Blue Bottle", "Blue Bottle Coffee"`))
	require.True(t, strings.Contains(q2.Instructions, `known as "ZOO MARKET".`))
	require.False(t, strings.Contains(q1.Instructions, "{{"))
	id, ok := keys.ID("p2")
	require.True(t, ok)
	require.Equal(t, philz.ID, id)

	all, err := json.Marshal(req.Questions)
	require.NoError(t, err)
	require.False(t, uuidPattern.MatchString(string(all)))
	require.False(t, uuidPattern.MatchString(string(state)))
}

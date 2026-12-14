package model

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/shared/errs"
)

const msgRange = "This value is out of range."

func TestAskAIRequest_Validate(t *testing.T) {
	schema := func(name string, size int) *AskAISchema {
		// size counts the name and the json together.
		body := `{"type":"object"}`
		pad := size - len(name) - len(body)
		return &AskAISchema{Name: name, JSON: json.RawMessage(`{"type":"object"` + strings.Repeat(" ", pad) + `}`)}
	}
	cases := []struct {
		name string
		req  AskAIRequest
		want *appFieldWant
	}{
		{"minimal", AskAIRequest{Prompt: "p"}, nil},
		{"system at the limit", AskAIRequest{System: strings.Repeat("s", 8192), Prompt: "p"}, nil},
		{"system over", AskAIRequest{System: strings.Repeat("s", 8193), Prompt: "p"}, &appFieldWant{"system", errs.CodeTooLong, msgTooLong}},
		{"system counts bytes", AskAIRequest{System: strings.Repeat("é", 4097), Prompt: "p"}, &appFieldWant{"system", errs.CodeTooLong, msgTooLong}},
		{"empty prompt", AskAIRequest{Prompt: ""}, &appFieldWant{"prompt", errs.CodeIsBlank, msgBlank}},
		{"prompt at the limit", AskAIRequest{Prompt: strings.Repeat("p", 65536)}, nil},
		{"prompt over", AskAIRequest{Prompt: strings.Repeat("p", 65537)}, &appFieldWant{"prompt", errs.CodeTooLong, msgTooLong}},
		{"schema at the limit", AskAIRequest{Prompt: "p", Schema: schema("reply", 16384)}, nil},
		{"schema over counting its name", AskAIRequest{Prompt: "p", Schema: schema("reply", 16385)}, &appFieldWant{"schema", errs.CodeTooLong, msgTooLong}},
		{"schema name of 64", AskAIRequest{Prompt: "p", Schema: schema(strings.Repeat("a", 64), 100)}, nil},
		{"schema name of 65", AskAIRequest{Prompt: "p", Schema: schema(strings.Repeat("a", 65), 100)}, &appFieldWant{"schema", errs.CodeInvalidFormat, msgFormat}},
		{"schema name with a dot", AskAIRequest{Prompt: "p", Schema: schema("re.ply", 100)}, &appFieldWant{"schema", errs.CodeInvalidFormat, msgFormat}},
		{"schema without a name", AskAIRequest{Prompt: "p", Schema: schema("", 100)}, &appFieldWant{"schema", errs.CodeInvalidFormat, msgFormat}},
		{"schema name of every class", AskAIRequest{Prompt: "p", Schema: schema("Re_ply-2", 100)}, nil},
	}
	for _, c := range cases {
		assertAppValidation(t, c.name, c.req, c.want)
	}
}

func yesno() AIDecisionQuestion {
	return AIDecisionQuestion{Type: "yesno", Instructions: "i", Criteria: map[string]string{"true": "t", "false": "f"}}
}

func choiceOf(n int) AIDecisionQuestion {
	q := AIDecisionQuestion{Type: "choice", Instructions: "i", Criteria: map[string]string{}}
	for i := range n {
		q.Criteria[fmt.Sprintf("o%d", i)] = "d"
	}
	return q
}

func questions(n int) map[string]AIDecisionQuestion {
	out := map[string]AIDecisionQuestion{}
	for i := range n {
		out[fmt.Sprintf("q%d", i)] = yesno()
	}
	return out
}

func TestMakeAIDecisionRequest_Validate(t *testing.T) {
	one := func(q AIDecisionQuestion) map[string]AIDecisionQuestion {
		return map[string]AIDecisionQuestion{"q1": q}
	}
	edit := func(q AIDecisionQuestion, f func(*AIDecisionQuestion)) AIDecisionQuestion { f(&q); return q }
	state := func(size int) json.RawMessage {
		return json.RawMessage(`{"a":"` + strings.Repeat("x", size-8) + `"}`)
	}
	qs := &appFieldWant{"questions", errs.CodeInvalidFormat, msgFormat}
	cases := []struct {
		name string
		req  MakeAIDecisionRequest
		want *appFieldWant
	}{
		{"yesno", MakeAIDecisionRequest{Questions: one(yesno())}, nil},
		{"choice of two", MakeAIDecisionRequest{Questions: one(choiceOf(2))}, nil},
		{"choice of fifty", MakeAIDecisionRequest{Questions: one(choiceOf(50))}, nil},
		{"choice of one", MakeAIDecisionRequest{Questions: one(choiceOf(1))}, &appFieldWant{"questions", errs.CodeOutOfRange, msgRange}},
		{"choice of fifty-one", MakeAIDecisionRequest{Questions: one(choiceOf(51))}, &appFieldWant{"questions", errs.CodeOutOfRange, msgRange}},
		{"no questions", MakeAIDecisionRequest{}, &appFieldWant{"questions", errs.CodeIsBlank, msgBlank}},
		{"25 questions", MakeAIDecisionRequest{Questions: questions(25)}, nil},
		{"26 questions", MakeAIDecisionRequest{Questions: questions(26)}, &appFieldWant{"questions", errs.CodeOutOfRange, msgRange}},
		{"unknown type", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) { q.Type = "noul" }))}, &appFieldWant{"questions", errs.CodeInvalidChoice, msgChoice}},
		{"yesno with a third criterion", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) {
			q.Criteria = map[string]string{"true": "t", "false": "f", "maybe": "m"}
		}))}, qs},
		{"yesno with other keys", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) { q.Criteria = map[string]string{"yes": "t", "no": "f"} }))}, qs},
		{"yesno with true only", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) { q.Criteria = map[string]string{"true": "t"} }))}, qs},
		{"question id of 32", MakeAIDecisionRequest{Questions: map[string]AIDecisionQuestion{strings.Repeat("q", 32): yesno()}}, nil},
		{"question id of 33", MakeAIDecisionRequest{Questions: map[string]AIDecisionQuestion{strings.Repeat("q", 33): yesno()}}, qs},
		{"question id in capitals", MakeAIDecisionRequest{Questions: map[string]AIDecisionQuestion{"Q1": yesno()}}, qs},
		{"empty question id", MakeAIDecisionRequest{Questions: map[string]AIDecisionQuestion{"": yesno()}}, qs},
		{"option key with a dash", MakeAIDecisionRequest{Questions: one(AIDecisionQuestion{Type: "choice", Instructions: "i", Criteria: map[string]string{"a-b": "d", "c": "d"}})}, qs},
		{"option key of 33", MakeAIDecisionRequest{Questions: one(AIDecisionQuestion{Type: "choice", Instructions: "i", Criteria: map[string]string{strings.Repeat("a", 33): "d", "c": "d"}})}, qs},
		{"empty instructions", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) { q.Instructions = "" }))}, &appFieldWant{"questions", errs.CodeIsBlank, msgBlank}},
		{"instructions at the limit", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) { q.Instructions = strings.Repeat("i", 2048) }))}, nil},
		{"instructions over", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) { q.Instructions = strings.Repeat("i", 2049) }))}, &appFieldWant{"questions", errs.CodeTooLong, msgTooLong}},
		{"criterion at the limit", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) { q.Criteria["true"] = strings.Repeat("c", 2048) }))}, nil},
		{"criterion over", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) { q.Criteria["true"] = strings.Repeat("c", 2049) }))}, &appFieldWant{"questions", errs.CodeTooLong, msgTooLong}},
		{"empty criterion", MakeAIDecisionRequest{Questions: one(edit(yesno(), func(q *AIDecisionQuestion) { q.Criteria["true"] = "" }))}, nil},
		{"state at the limit", MakeAIDecisionRequest{State: state(16384), Questions: one(yesno())}, nil},
		{"state over", MakeAIDecisionRequest{State: state(16385), Questions: one(yesno())}, &appFieldWant{"state", errs.CodeTooLong, msgTooLong}},
		{"state an array", MakeAIDecisionRequest{State: json.RawMessage(`[1,2]`), Questions: one(yesno())}, &appFieldWant{"state", errs.CodeInvalidFormat, msgFormat}},
		{"state a string", MakeAIDecisionRequest{State: json.RawMessage(`"s"`), Questions: one(yesno())}, &appFieldWant{"state", errs.CodeInvalidFormat, msgFormat}},
		{"state null", MakeAIDecisionRequest{State: json.RawMessage(`null`), Questions: one(yesno())}, nil},
		{"state empty object", MakeAIDecisionRequest{State: json.RawMessage(`{}`), Questions: one(yesno())}, nil},
	}
	for _, c := range cases {
		assertAppValidation(t, c.name, c.req, c.want)
	}
}

func TestAIRequests_DecodedFromJSON(t *testing.T) {
	var ask AskAIRequest
	if err := json.Unmarshal([]byte(`{"system":"s","prompt":"p","schema":{"name":"reply","json":{"type":"object"}}}`), &ask); err != nil {
		t.Fatal(err)
	}
	if ask.Schema == nil || ask.Schema.Name != "reply" || string(ask.Schema.JSON) != `{"type":"object"}` || ask.Validate() != nil {
		t.Fatalf("%+v", ask)
	}
	var d MakeAIDecisionRequest
	if err := json.Unmarshal([]byte(`{"state":null,"questions":{"q1":{"type":"yesno","instructions":"i","criteria":{"true":"t","false":"f"}}}}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.StateObject() != nil || d.Validate() != nil {
		t.Fatalf("state null: %q %v", d.StateObject(), d.Validate())
	}
	if err := json.Unmarshal([]byte(`{"state":{"k":1},"questions":{}}`), &d); err != nil {
		t.Fatal(err)
	}
	if string(d.StateObject()) != `{"k":1}` {
		t.Fatalf("state %q", d.StateObject())
	}
}

func TestAIDecisionAnswer_Wire(t *testing.T) {
	zero, conf := 0.0, 0.5
	for _, c := range []struct {
		a    AIDecisionAnswer
		want string
	}{
		{AIDecisionAnswer{Type: "none"}, `{"type":"none"}`},
		{AIDecisionAnswer{Type: "yesno", Value: &zero, Confidence: &conf}, `{"type":"yesno","value":0,"confidence":0.5}`},
		{AIDecisionAnswer{Type: "choice", Choice: "a", Confidence: &conf, Probabilities: map[string]float64{"a": 1}}, `{"type":"choice","choice":"a","confidence":0.5,"probabilities":{"a":1}}`},
	} {
		raw, err := json.Marshal(c.a)
		if err != nil || string(raw) != c.want {
			t.Errorf("%s %v, want %s", raw, err, c.want)
		}
	}
}

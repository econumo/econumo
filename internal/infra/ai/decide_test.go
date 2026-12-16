package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func decideClient(url string) *Client {
	return New(Config{DecisionsURL: url, APIKey: "key", DecisionModel: "openai/gpt-6-luna-decisions"})
}

func TestDecide_SendsOpenRouterShape(t *testing.T) {
	var gotPath, gotAuth, gotType string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotType = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		_, _ = io.WriteString(w, `{"answers":{"a1":{"type":"noul","noul":0.5}}}`)
	}))
	defer srv.Close()

	req := DecisionRequest{
		State: map[string]any{"account": "Visa Gold"},
		Questions: map[string]Question{
			"a1": {Type: QuestionNoul, Instructions: "Is it savings?", Criteria: map[string]string{"true": "x", "false": "y"}},
		},
	}
	if _, err := decideClient(srv.URL+"/api/alpha/decisions").Decide(context.Background(), "u1", req); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/alpha/decisions" || gotAuth != "Bearer key" || gotType != "application/json" {
		t.Fatalf("path %q auth %q content-type %q", gotPath, gotAuth, gotType)
	}
	want := map[string]any{
		"model": "openai/gpt-6-luna-decisions",
		"state": map[string]any{"account": "Visa Gold"},
		"questions": map[string]any{
			"a1": map[string]any{"type": "noul", "instructions": "Is it savings?", "criteria": map[string]any{"true": "x", "false": "y"}},
		},
	}
	if !reflect.DeepEqual(gotBody, want) {
		t.Fatalf("body = %v\nwant %v", gotBody, want)
	}
}

func TestDecide_OmitsNilCriteria(t *testing.T) {
	raw, err := json.Marshal(Question{Type: QuestionChoice, Instructions: "i"})
	if err != nil || string(raw) != `{"type":"choice","instructions":"i"}` {
		t.Fatalf("question = %s, %v", raw, err)
	}
}

func TestDecide_ParsesAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"model":"m","answers":{"a1":{"type":"noul","noul":0.11},"c1":{"type":"choice","choice":"card","probabilities":{"card":1},"confidence":0.91},"c2":{"type":"refusal"}},"usage":{},"id":"gen-dec-1","provider":"OpenAI"}`)
	}))
	defer srv.Close()
	got, err := decideClient(srv.URL).Decide(context.Background(), "u1", DecisionRequest{Questions: map[string]Question{"a1": {}, "c1": {}, "c2": {}}})
	if err != nil {
		t.Fatal(err)
	}
	if got["a1"].Type != QuestionNoul || got["a1"].Noul != 0.11 || got["a1"].Refused() {
		t.Fatalf("a1 = %+v", got["a1"])
	}
	if got["c1"].Choice != "card" || got["c1"].Confidence != 0.91 || got["c1"].Refused() {
		t.Fatalf("c1 = %+v", got["c1"])
	}
	if !got["c2"].Refused() {
		t.Fatalf("c2 = %+v", got["c2"])
	}
}

// A choice answer keeps its per-option probabilities; an unreadable
// probabilities field leaves them empty and keeps the answer.
func TestDecide_ParsesProbabilities(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"answers":{`+
			`"c1":{"type":"choice","choice":"savings","confidence":0.6,"probabilities":{"savings":0.6,"wallet":0.3,"paid":0.1}},`+
			`"c2":{"type":"choice","choice":"wallet","confidence":0.7,"probabilities":"lots"},`+
			`"c3":{"type":"choice","choice":"paid","confidence":0.8,"probabilities":{"paid":0.8,"wallet":"x"}},`+
			`"c4":{"type":"choice","choice":"home","confidence":0.9}}}`)
	}))
	defer srv.Close()
	got, err := decideClient(srv.URL).Decide(context.Background(), "u1", DecisionRequest{Questions: map[string]Question{"c1": {}, "c2": {}, "c3": {}, "c4": {}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]float64{"savings": 0.6, "wallet": 0.3, "paid": 0.1}; !reflect.DeepEqual(got["c1"].Probabilities, want) || got["c1"].Choice != "savings" || got["c1"].Confidence != 0.6 {
		t.Fatalf("c1 = %+v", got["c1"])
	}
	for id, choice := range map[string]string{"c2": "wallet", "c3": "paid", "c4": "home"} {
		a, ok := got[id]
		if !ok || a.Type != QuestionChoice || a.Choice != choice || len(a.Probabilities) != 0 {
			t.Fatalf("%s = %+v (present %v)", id, a, ok)
		}
	}
}

func TestDecide_SignsPerUser(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"answers":{}}`)
	}))
	defer srv.Close()
	c := New(Config{DecisionsURL: srv.URL, APIKey: "ignored", DecisionModel: "d", Sign: func(uid string) (string, error) { return "tok-for-" + uid, nil }})
	if _, err := c.Decide(context.Background(), "u7", DecisionRequest{Questions: map[string]Question{"a1": {}}}); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok-for-u7" {
		t.Fatalf("auth = %q", gotAuth)
	}
}

func TestDecide_HTTPErrorHidesBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"bad key sk-SECRET"}`)
	}))
	defer srv.Close()
	_, err := decideClient(srv.URL).Decide(context.Background(), "u1", DecisionRequest{Questions: map[string]Question{"a1": {}}})
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != http.StatusBadRequest || he.Dialect != "decisions" {
		t.Fatalf("err = %T %v", err, err)
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("error echoes the body: %v", err)
	}
}

func TestDecide_MalformedReply(t *testing.T) {
	for _, body := range []string{`{"answers":5}`, `not json`, `{}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
		_, err := decideClient(srv.URL).Decide(context.Background(), "u1", DecisionRequest{Questions: map[string]Question{"a1": {}}})
		srv.Close()
		if !errors.Is(err, ErrMalformedResponse) {
			t.Fatalf("%s: err = %v", body, err)
		}
	}
}

func TestDecide_NotConfigured(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"answers":{}}`)
	}))
	defer srv.Close()
	req := DecisionRequest{Questions: map[string]Question{"a1": {}}}
	for _, cfg := range []Config{
		{DecisionsURL: "", DecisionModel: "d", APIKey: "k"},
		{DecisionsURL: srv.URL, DecisionModel: "", APIKey: "k"},
	} {
		if _, err := New(cfg).Decide(context.Background(), "u1", req); err == nil {
			t.Fatalf("%+v: expected an error", cfg)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

type fakeDecider struct {
	mu       sync.Mutex
	sizes    []int
	states   []any
	fail     func(firstID string) bool
	delay    time.Duration
	inFlight atomic.Int64
	maxSeen  atomic.Int64
}

func (f *fakeDecider) Decide(ctx context.Context, userID string, req DecisionRequest) (map[string]Answer, error) {
	n := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		m := f.maxSeen.Load()
		if n <= m || f.maxSeen.CompareAndSwap(m, n) {
			break
		}
	}
	time.Sleep(f.delay)
	ids := make([]string, 0, len(req.Questions))
	for id := range req.Questions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	f.mu.Lock()
	f.sizes = append(f.sizes, len(ids))
	f.states = append(f.states, req.State)
	f.mu.Unlock()
	if f.fail != nil && f.fail(ids[0]) {
		return nil, errors.New("part failed")
	}
	out := make(map[string]Answer, len(ids))
	for _, id := range ids {
		out[id] = Answer{Type: QuestionNoul, Noul: 0.5}
	}
	return out, nil
}

func questions(n int) map[string]Question {
	qs := make(map[string]Question, n)
	for i := range n {
		qs[fmt.Sprintf("q%03d", i)] = Question{Type: QuestionNoul, Instructions: "i"}
	}
	return qs
}

func sortedSizes(f *fakeDecider) []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := append([]int(nil), f.sizes...)
	sort.Sort(sort.Reverse(sort.IntSlice(s)))
	return s
}

func TestDecideAll_SplitsAndKeepsPartialAnswers(t *testing.T) {
	state := map[string]any{"k": "v"}
	// Sorted ids put q025..q049 in the second part.
	f := &fakeDecider{fail: func(first string) bool { return first == "q025" }}
	got, err := DecideAll(context.Background(), f, "u1", DecisionRequest{State: state, Questions: questions(60)}, 25)
	if err == nil {
		t.Fatal("a failed part must surface an error")
	}
	if !reflect.DeepEqual(sortedSizes(f), []int{25, 25, 10}) {
		t.Fatalf("sizes = %v", f.sizes)
	}
	for _, s := range f.states {
		if !reflect.DeepEqual(s, state) {
			t.Fatalf("state = %v", s)
		}
	}
	if len(got) != 35 {
		t.Fatalf("answers = %d, want 35", len(got))
	}
	if _, ok := got["q030"]; ok {
		t.Fatal("q030 belongs to the failed part")
	}
	if _, ok := got["q000"]; !ok {
		t.Fatal("q000 missing")
	}
	if _, ok := got["q059"]; !ok {
		t.Fatal("q059 missing")
	}
}

func TestDecideAll_AllSucceed(t *testing.T) {
	f := &fakeDecider{}
	got, err := DecideAll(context.Background(), f, "u1", DecisionRequest{Questions: questions(3)}, 25)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %d answers, err %v", len(got), err)
	}
}

func TestDecideAll_CapsAt200(t *testing.T) {
	f := &fakeDecider{}
	if _, err := DecideAll(context.Background(), f, "u1", DecisionRequest{Questions: questions(450)}, 500); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sortedSizes(f), []int{200, 200, 50}) {
		t.Fatalf("sizes = %v", f.sizes)
	}
}

func TestDecideAll_AtMostFourInFlight(t *testing.T) {
	f := &fakeDecider{delay: 20 * time.Millisecond}
	got, err := DecideAll(context.Background(), f, "u1", DecisionRequest{Questions: questions(40)}, 2)
	if err != nil || len(got) != 40 {
		t.Fatalf("got %d answers, err %v", len(got), err)
	}
	if m := f.maxSeen.Load(); m > 4 || m < 2 {
		t.Fatalf("max in flight = %d", m)
	}
}

func TestDecide_SkipsMalformedAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"answers":{"c1":{"type":"choice","choice":"card","confidence":"high"},"a1":{"type":"noul","noul":0.4}}}`)
	}))
	defer srv.Close()
	got, err := decideClient(srv.URL).Decide(context.Background(), "u1", DecisionRequest{Questions: map[string]Question{"a1": {}, "c1": {}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["c1"]; ok {
		t.Fatalf("malformed c1 must be left unanswered: %+v", got["c1"])
	}
	if got["a1"].Noul != 0.4 {
		t.Fatalf("a1 = %+v", got["a1"])
	}
}

func TestDecide_RefusesOversizedRequests(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"answers":{}}`)
	}))
	defer srv.Close()
	options := make(map[string]string, MaxDecisionChoices+1)
	for i := range MaxDecisionChoices + 1 {
		options[fmt.Sprintf("o%d", i)] = "d"
	}
	for name, qs := range map[string]map[string]Question{
		"too many questions": questions(MaxDecisionQuestions + 1),
		"too many choices":   {"c1": {Type: QuestionChoice, Instructions: "i", Criteria: options}},
	} {
		if _, err := decideClient(srv.URL).Decide(context.Background(), "u1", DecisionRequest{Questions: qs}); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("calls = %d", calls.Load())
	}
	delete(options, "o0")
	if _, err := decideClient(srv.URL).Decide(context.Background(), "u1", DecisionRequest{Questions: map[string]Question{"c1": {Type: QuestionChoice, Criteria: options}}}); err != nil {
		t.Fatalf("255 options must pass: %v", err)
	}
}

func TestDecide_NilStateSendsEmptyObject(t *testing.T) {
	var state json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State json.RawMessage `json:"state"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		state = body.State
		_, _ = io.WriteString(w, `{"answers":{}}`)
	}))
	defer srv.Close()
	if _, err := decideClient(srv.URL).Decide(context.Background(), "u1", DecisionRequest{Questions: map[string]Question{"a1": {}}}); err != nil {
		t.Fatal(err)
	}
	if string(state) != "{}" {
		t.Fatalf("state = %s", state)
	}
}

type panickingDecider struct{}

func (panickingDecider) Decide(context.Context, string, DecisionRequest) (map[string]Answer, error) {
	panic("boom")
}

// A part runs on its own goroutine, out of reach of the caller's recover, so a
// panic there becomes that part's error instead of ending the process.
func TestDecideAll_PanicIsAnError(t *testing.T) {
	got, err := DecideAll(context.Background(), panickingDecider{}, "u1", DecisionRequest{Questions: questions(3)}, 0)
	if err == nil || len(got) != 0 {
		t.Fatalf("answers = %v, err = %v", got, err)
	}
	if strings.Contains(err.Error(), "boom") {
		t.Fatalf("error echoes the panic value: %v", err)
	}
}

// Each part gets the state stateFor builds from exactly that part's sorted
// question ids; a part stateFor declines is not sent and is no error.
func TestDecideAllParts_StatePerPart(t *testing.T) {
	var mu sync.Mutex
	var seen [][]string
	f := &fakeDecider{}
	stateFor := func(_ context.Context, ids []string) (any, bool) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, append([]string(nil), ids...))
		return strings.Join(ids, ","), ids[0] != "q050"
	}
	got, err := DecideAllParts(context.Background(), f, "u1", DecisionRequest{State: "shared", Questions: questions(60)}, 25, stateFor)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(seen, func(i, j int) bool { return seen[i][0] < seen[j][0] })
	if len(seen) != 3 || len(seen[0]) != 25 || seen[0][0] != "q000" || seen[0][24] != "q024" || seen[1][0] != "q025" || seen[2][0] != "q050" || len(seen[2]) != 10 {
		t.Fatalf("parts = %v", seen)
	}
	if !sort.StringsAreSorted(seen[0]) {
		t.Fatalf("ids not sorted: %v", seen[0])
	}
	if !reflect.DeepEqual(sortedSizes(f), []int{25, 25}) {
		t.Fatalf("sent sizes = %v, want the declined part unsent", f.sizes)
	}
	for _, s := range f.states {
		if s == "shared" || !strings.HasPrefix(s.(string), "q0") {
			t.Fatalf("state = %v", s)
		}
	}
	if len(got) != 50 {
		t.Fatalf("answers = %d", len(got))
	}
}

func TestDecideAllParts_StateForPanicIsAnError(t *testing.T) {
	f := &fakeDecider{}
	_, err := DecideAllParts(context.Background(), f, "u1", DecisionRequest{Questions: questions(3)}, 25, func(context.Context, []string) (any, bool) { panic("boom") })
	if !errors.Is(err, errDecisionPanicked) || len(f.sizes) != 0 {
		t.Fatalf("err = %v, sent %d", err, len(f.sizes))
	}
}

func TestAnswer_HasNoul(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		has  bool
		noul float64
	}{
		{`{"type":"noul","noul":0}`, true, 0},
		{`{"type":"noul","noul":0.7}`, true, 0.7},
		{`{"type":"noul"}`, false, 0},
		{`{"type":"noul","noul":null}`, false, 0},
	} {
		var a Answer
		if err := json.Unmarshal([]byte(tc.raw), &a); err != nil {
			t.Fatalf("%s: %v", tc.raw, err)
		}
		if a.HasNoul != tc.has || a.Noul != tc.noul || a.Type != "noul" {
			t.Fatalf("%s: %+v", tc.raw, a)
		}
	}
}

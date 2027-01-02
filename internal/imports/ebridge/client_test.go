package ebridge_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/ebridge"
	"github.com/econumo/econumo/internal/model"
)

const (
	secret    = "0123456789abcdef0123456789abcdef"
	answerKey = "BuP-V6bdcEh-2tn5bO53ko1a7P68gp7kIXXgnlyaOAI"
)

type bridge struct {
	model.EBridge
	status  int
	body    string
	header  http.Header
	request []byte
	seen    *http.Request
}

func newBridge(t *testing.T, body string) *bridge {
	t.Helper()
	b := &bridge{status: http.StatusOK, body: body, header: http.Header{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.seen = r
		b.request, _ = io.ReadAll(r.Body)
		for k, v := range b.header {
			w.Header()[k] = v
		}
		w.WriteHeader(b.status)
		_, _ = io.WriteString(w, b.body)
	}))
	t.Cleanup(srv.Close)
	b.EBridge = model.EBridge{ID: "example", Name: "Example", Address: srv.URL, Secret: secret}
	return b
}

func dataURL(t *testing.T, kind string, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, w, h))
	var err error
	if kind == "png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return "data:image/" + kind + ";base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func services(t *testing.T, body string) ebridge.ServiceList {
	t.Helper()
	b := newBridge(t, body)
	got, err := ebridge.New(nil).Services(context.Background(), b.EBridge)
	if err != nil {
		t.Fatal(err)
	}
	if h := b.seen.Header.Get("Authorization"); h != "Bearer "+secret || b.seen.URL.Path != "/v1/services" {
		t.Fatalf("request %s with %q", b.seen.URL, h)
	}
	return got
}

func TestServices_ReadsEveryField(t *testing.T) {
	logo := dataURL(t, "png", 64, 64)
	got := services(t, `{"answer_key":"`+answerKey+`","future":1,"services":[{
		"id":"citybank","name":" City Bank ","aliases":["Сіті Банк",""],"countries":["UA","ua","XXX"],"logo":"`+logo+`",
		"background":true,"max_days":90,"banks":["Lakeside Bank"],"bank_search":true,
		"banks_url":"https://hub.example.com/search","signup_url":"https://hub.example.com","unknown":{}}]}`)
	want := ebridge.ServiceList{AnswerKey: answerKey, Services: []model.EBridgeService{{
		ID: "citybank", Name: "City Bank", Aliases: []string{"Сіті Банк"}, Countries: []string{"UA"}, Logo: logo,
		Background: true, MaxDays: 90, Banks: []string{"Lakeside Bank"}, BankSearch: true,
		BanksURL: "https://hub.example.com/search", SignupURL: "https://hub.example.com",
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("services\n%+v\nwant\n%+v", got, want)
	}
}

func TestServices_DropsWhatItCannotUse(t *testing.T) {
	svg := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg onload="alert(1)"/>`))
	many := make([]string, 20001)
	for i := range many {
		many[i] = fmt.Sprintf("Bank %d", i)
	}
	banks, _ := json.Marshal(many)
	got := services(t, `{"answer_key":null,"services":[
		{"id":"a","name":"First","logo":"`+svg+`","banks_url":"http://x.example","signup_url":"javascript:alert(1)","max_days":-1,"countries":null},
		{"id":"a","name":"Second"},
		{"id":"Bad_Id","name":"Bad"},{"id":"noname"},{"id":"typed","name":7},7,
		{"id":"b","name":"B","needs":["telepathy"],"logo":"`+dataURL(t, "png", 3000, 3000)+`"},
		{"id":"c","name":"`+strings.Repeat("я", 101)+`","needs":[]},
		{"id":"d","name":"D","banks":`+string(banks)+`},
		{"id":"e","name":"E","banks":["Lake Bank","Lake Union","LAKE bank "]}]}`)
	if got.AnswerKey != "" || got.KeyInvalid {
		t.Fatalf("a null key read as %q, invalid %v", got.AnswerKey, got.KeyInvalid)
	}
	var ids []string
	for _, s := range got.Services {
		ids = append(ids, s.ID)
	}
	if !reflect.DeepEqual(ids, []string{"a", "b", "c", "d", "e"}) {
		t.Fatalf("services %v", ids)
	}
	if want := (model.EBridgeService{ID: "a", Name: "First", MaxDays: 400}); !reflect.DeepEqual(got.Services[0], want) {
		t.Errorf("a = %+v", got.Services[0])
	}
	if s := got.Services[1]; !s.NeedsNewer || s.Logo != "" {
		t.Errorf("b = %+v", s)
	}
	if s := got.Services[2]; s.NeedsNewer || len([]rune(s.Name)) != 100 {
		t.Errorf("c = %+v", s)
	}
	if n := len(got.Services[3].Banks); n != 20000 {
		t.Errorf("d has %d banks", n)
	}
	if e := got.Services[4].Banks; !reflect.DeepEqual(e, []string{"Lake Bank", "Lake Union"}) {
		t.Errorf("a bank named twice: %q", e)
	}
}

func TestServices_Failures(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"wrong secret", 401, `{}`, ebridge.ErrBridgeSecret},
		{"server error", 500, `{"services":[]}`, ebridge.ErrBridgeAnswer},
		{"html", 200, `<html>`, ebridge.ErrBridgeAnswer},
		{"no list", 200, `{}`, ebridge.ErrBridgeAnswer},
		{"over 4 MiB", 200, `{"services":[],"x":"` + strings.Repeat("a", 4<<20) + `"}`, ebridge.ErrBridgeAnswer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := newBridge(t, tc.body)
			b.status = tc.status
			if _, err := ebridge.New(nil).Services(ctx, b.EBridge); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
	down := newBridge(t, "")
	down.Address = "http://127.0.0.1:1"
	if _, err := ebridge.New(nil).Services(ctx, down.EBridge); !errors.Is(err, ebridge.ErrBridgeUnavailable) {
		t.Fatalf("no bridge: %v", err)
	}
}

func TestServices_NeverFollowsARedirect(t *testing.T) {
	other := newBridge(t, `{"services":[]}`)
	b := newBridge(t, "")
	b.status = http.StatusTemporaryRedirect
	b.header.Set("Location", other.Address+"/v1/services")
	if _, err := ebridge.New(nil).Services(context.Background(), b.EBridge); !errors.Is(err, ebridge.ErrBridgeAnswer) {
		t.Fatalf("err = %v", err)
	}
	if other.seen != nil {
		t.Fatal("the redirect was followed")
	}
}

func TestServices_AnInvalidKeyIsNotAMissingOne(t *testing.T) {
	zero := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, key := range []string{`"short"`, `"` + answerKey + `="`, `7`, `"` + zero + `"`} {
		got := services(t, `{"answer_key":`+key+`,"services":[{"id":"a","name":"A"}]}`)
		if got.AnswerKey != "" || !got.KeyInvalid || len(got.Services) != 1 {
			t.Errorf("key %s = %+v", key, got)
		}
	}
}

func TestSearchBanks(t *testing.T) {
	ctx := context.Background()
	logo := dataURL(t, "jpeg", 32, 32)
	items := make([]string, 60)
	for i := range items {
		items[i] = fmt.Sprintf(`{"name":"Bank %d","logo":%q}`, i, logo)
	}
	b := newBridge(t, `{"banks":[{"name":""},`+strings.Join(items, ",")+`]}`)
	got := ebridge.New(nil).SearchBanks(ctx, b.EBridge, "hub", "la ke&service=x")
	if len(got) != 50 || got[0].Name != "Bank 0" || got[0].Logo != logo {
		t.Fatalf("%d banks, first %+v", len(got), got[0].Name)
	}
	if q := b.seen.URL.Query(); q.Get("service") != "hub" || q.Get("query") != "la ke&service=x" || b.seen.URL.Path != "/v1/banks" {
		t.Fatalf("asked %s", b.seen.URL)
	}
	b.status = 500
	if got := ebridge.New(nil).SearchBanks(ctx, b.EBridge, "hub", "lake"); len(got) != 0 {
		t.Fatalf("a failed search gave %v", got)
	}
}

func call(t *testing.T, body string) imports.EBridgeAnswer {
	t.Helper()
	b := newBridge(t, body)
	got, err := ebridge.New(nil).Call(context.Background(), b.EBridge, imports.EBridgeRequest{Service: "citybank"})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCall_SendsTheRequestOfTheGuide(t *testing.T) {
	b := newBridge(t, `{"error":"needs_user"}`)
	conn := "v1.abc"
	req := imports.EBridgeRequest{
		Service: "citybank", ConnectionID: "c.0", Connection: &conn, Session: "s1",
		Start: time.Unix(1772316000, 0), End: time.Unix(1772402400, 0), Interactive: true,
		Language: "uk", Timezone: "Europe/Kyiv", CallbackURL: "https://e.example/import/bridge-callback",
		Ask: "q2", Answers: map[string]string{"code": "004217"},
	}
	send := func(req imports.EBridgeRequest) map[string]any {
		t.Helper()
		if _, err := ebridge.New(nil).Call(context.Background(), b.EBridge, req); err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b.request, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	want := map[string]any{
		"service": "citybank", "connection_id": "c.0", "connection": "v1.abc", "session": "s1", "balances_only": false,
		"start_date": 1772316000.0, "end_date": 1772402400.0, "interactive": true, "language": "uk", "timezone": "Europe/Kyiv",
		"callback_url": "https://e.example/import/bridge-callback", "ask": "q2", "answers": map[string]any{"code": "004217"},
	}
	if got := send(req); !reflect.DeepEqual(got, want) {
		t.Fatalf("sent %v\nwant %v", got, want)
	}
	if b.seen.Method != http.MethodPost || b.seen.URL.Path != "/v1/accounts" || b.seen.Header.Get("Authorization") != "Bearer "+secret {
		t.Fatalf("request %s %s", b.seen.Method, b.seen.URL)
	}

	req.Connection, req.BalancesOnly, req.Answers, req.AnswersSealed = nil, true, nil, "sealed"
	delete(want, "start_date")
	delete(want, "end_date")
	delete(want, "answers")
	want["connection"], want["balances_only"], want["answers_sealed"] = nil, true, "sealed"
	if got := send(req); !reflect.DeepEqual(got, want) {
		t.Fatalf("sent %v\nwant %v", got, want)
	}

	req.Answers, req.AnswersSealed = map[string]string{}, ""
	if got := send(req); !reflect.DeepEqual(got["answers"], map[string]any{}) {
		t.Fatalf("OK was sent as %v", got["answers"])
	}
}

func TestCall_Accounts(t *testing.T) {
	long := strings.Repeat("я", 400)
	errorsJSON, _ := json.Marshal(append([]string{long, "a\u0007b"}, make([]string, 100)...))
	got := call(t, `{"connection":"v1.new","fetched_at":1772000000,"ask":null,"error":"","errors":`+string(errorsJSON)+`,"accounts":[{
		"id":"checking","name":"Checking","currency":"UAH","balance":"1520.37","org":{"name":"Lakeside"},"transactions":[
		{"id":"t1","posted":1772366400,"amount":"-4.50","payee":"Corner Coffee"},
		{"id":"hold-8","pending":true,"transacted_at":1772370000,"amount":"-12.00"}]}]}`)
	if got.Accounts == nil || got.Error != "" || got.Ask != nil || got.Connection != "v1.new" || got.FetchedAt.Unix() != 1772000000 {
		t.Fatalf("answer %+v", got)
	}
	r := got.Accounts
	if len(r.Accounts) != 1 || r.Accounts[0].OrgName != "Lakeside" || len(r.Transactions) != 1 || len(r.Pending) != 1 || !r.PendingAsked || !r.ErrorsReported {
		t.Fatalf("accounts %+v", r)
	}
	if len(r.Warnings) > 50 || len([]rune(r.Warnings[0])) != 300 || r.Warnings[1] != "ab" {
		t.Fatalf("%d warnings", len(r.Warnings))
	}
	if got := call(t, `{"accounts":[],"fetched_at":99999999999}`); got.Accounts == nil || !got.FetchedAt.IsZero() {
		t.Fatalf("an empty list, or a time in the future: %+v", got)
	}
}

func TestCall_Errors(t *testing.T) {
	for body, want := range map[string]string{
		`{"error":"sign_in_again"}`: "sign_in_again",
		`{"error":"needs_user"}`:    "needs_user",
		`{"error":"unsupported"}`:   "unsupported",
		`{"error":"try_later"}`:     "try_later",
		`{"error":"on_fire"}`:       "try_later",
	} {
		if got := call(t, body); got.Error != want || got.Problem != "" {
			t.Errorf("%s = %+v", body, got)
		}
	}
	if got := call(t, `{"error":"try_later","retry_after":600,"connection":"v1.new"}`); got.RetryAfter != 600 || got.Connection != "v1.new" || got.NoAnswer {
		t.Errorf("retry_after = %+v", got)
	}
	if got := call(t, `{"error":"try_later","retry_after":-5}`); got.RetryAfter != 0 {
		t.Errorf("a negative retry_after = %d", got.RetryAfter)
	}
}

func TestCall_AnythingElseIsTryLater(t *testing.T) {
	acc := func(id string) string { return `{"id":"` + id + `","name":"A","currency":"EUR","balance":"1"}` }
	for name, body := range map[string]string{
		"html":               `<html>hunter2`,
		"nothing":            `{}`,
		"two kinds":          `{"error":"needs_user","accounts":[]}`,
		"ask and accounts":   `{"accounts":[],"ask":{"id":"q","text":"hunter2"}}`,
		"wrong type":         `{"accounts":"hunter2"}`,
		"repeated id":        `{"accounts":[` + acc("a") + `,` + acc("A") + `]}`,
		"space in id":        `{"accounts":[` + acc("a ") + `]}`,
		"no id":              `{"accounts":[` + acc("") + `]}`,
		"NUL in id":          `{"accounts":[` + acc(`a\u0000`) + `]}`,
		"huge connection":    `{"accounts":[],"connection":"` + strings.Repeat("a", 1<<20+1) + `"}`,
		"over 16 MiB":        `{"accounts":[],"x":"` + strings.Repeat("a", 16<<20) + `"}`,
		"typed error":        `{"error":7}`,
		"trailing something": `{"error":"needs_user"}{"error":"needs_user"}`,
	} {
		got := call(t, body)
		if got.Error != "try_later" || got.Accounts != nil || got.Ask != nil || got.Problem == "" || (got.NoAnswer != (name == "over 16 MiB")) {
			t.Errorf("%s = %+v", name, got)
		}
		if strings.Contains(got.Problem, "hunter2") {
			t.Errorf("%s: the problem repeats the answer: %q", name, got.Problem)
		}
	}
	b := newBridge(t, `{"accounts":[]}`)
	b.status = 503
	got, err := ebridge.New(nil).Call(context.Background(), b.EBridge, imports.EBridgeRequest{})
	if err != nil || got.Error != "try_later" || got.Problem == "" || !got.NoAnswer {
		t.Errorf("status 503 = %+v, %v", got, err)
	}
	b.status = 401
	if _, err := ebridge.New(nil).Call(context.Background(), b.EBridge, imports.EBridgeRequest{}); !errors.Is(err, ebridge.ErrBridgeSecret) {
		t.Errorf("status 401 = %v", err)
	}
	b.Address = "http://127.0.0.1:1"
	if got, err := ebridge.New(nil).Call(context.Background(), b.EBridge, imports.EBridgeRequest{}); err != nil || got.Error != "try_later" || !got.NoAnswer {
		t.Errorf("no bridge = %+v, %v", got, err)
	}
}

func TestCall_EndsWithTheBrowsersRequest(t *testing.T) {
	started := make(chan struct{})
	ended := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(ended)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	if _, err := ebridge.New(nil).Call(ctx, model.EBridge{Address: srv.URL, Secret: secret}, imports.EBridgeRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the request to the bridge goes on")
	}
}

func TestCall_Questions(t *testing.T) {
	img := dataURL(t, "png", 200, 80)
	state := strings.Repeat("s", 22)
	got := call(t, `{"connection":"v1.device","ask":{"id":"q1","title":"City Bank","text":"Sign\u0000 in\nnow \u202e<b>","error":"wrong_answer","image":"`+img+`","resend":true,"fields":[
		{"id":"login","type":"text","label":"Login","hint":"Phone"},
		{"id":"x","type":"hologram","label":"X"},
		{"id":"how","type":"choice","label":"How","options":[{"value":"sms","label":"SMS"}]}]}}`)
	want := &model.EBridgeQuestion{
		ID: "q1", Title: "City Bank", Text: "Sign in\nnow <b>", Error: "wrong_answer", Image: img, Resend: true,
		Fields: []model.EBridgeField{
			{ID: "login", Type: "text", Label: "Login", Hint: "Phone", Options: []model.EBridgeOption{}},
			{ID: "x", Type: "text", Label: "X", Options: []model.EBridgeOption{}},
			{ID: "how", Type: "choice", Label: "How", Options: []model.EBridgeOption{{Value: "sms", Label: "SMS"}}},
		},
	}
	if !reflect.DeepEqual(got.Ask, want) || got.Connection != "v1.device" || got.Error != "" {
		t.Fatalf("question\n%+v\nwant\n%+v", got.Ask, want)
	}
	if got := call(t, `{"ask":{"id":"q","text":"Go","link":{"url":"https://b.example/a?state=`+state+`","returns":true}}}`); got.Ask == nil ||
		*got.Ask.Link != (model.EBridgeLink{URL: "https://b.example/a?state=" + state, Returns: true}) {
		t.Fatalf("link = %+v", got)
	}
	for _, body := range []string{
		`{"ask":{"id":"q","text":"Read this","ok":true,"fields":[]}}`, `{"ask":{"id":"q","text":"Wait","error":"on_fire"}}`,
		`{"ask":{"id":"q","text":"Open","link":{"url":"https://b.example/a"}}}`,
		`{"ask":{"id":"q","text":"Agree there, then press OK","ok":true,"link":{"url":"https://b.example/a"}}}`,
		`{"ask":{"id":"q","text":"Make a token there","fields":[{"id":"token","type":"password","label":"Token"}],"link":{"url":"https://b.example/a"}}}`,
	} {
		if got := call(t, body); got.Ask == nil || got.Ask.Error != "" {
			t.Errorf("%s = %+v", body, got)
		}
	}
}

func TestCall_QuestionsOverALimitAreTryLater(t *testing.T) {
	field := func(id string) string { return `{"id":"` + id + `","type":"text","label":"L"}` }
	svg := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg/>`))
	fake := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg/>`))
	big := "data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, 512<<10+1))
	nine := make([]string, 9)
	for i := range nine {
		nine[i] = field(fmt.Sprint("f", i))
	}
	ask := func(rest string) string { return `{"connection":"v1.keep","ask":{"id":"q","text":"T",` + rest + `}}` }
	for name, body := range map[string]string{
		"no id":                  `{"connection":"v1.keep","ask":{"text":"T"}}`,
		"bad id":                 `{"connection":"v1.keep","ask":{"id":"q 1","text":"T"}}`,
		"no text":                `{"connection":"v1.keep","ask":{"id":"q"}}`,
		"long text":              `{"connection":"v1.keep","ask":{"id":"q","text":"` + strings.Repeat("я", 2001) + `"}}`,
		"long title":             ask(`"title":"` + strings.Repeat("я", 101) + `"`),
		"nine fields":            ask(`"fields":[` + strings.Join(nine, ",") + `]`),
		"no label":               ask(`"fields":[{"id":"a","type":"text"}]`),
		"long hint":              ask(`"fields":[{"id":"a","type":"text","label":"L","hint":"` + strings.Repeat("a", 201) + `"}]`),
		"field twice":            ask(`"fields":[` + field("a") + `,` + field("a") + `]`),
		"taken id":               ask(`"fields":[` + field("resend") + `]`),
		"other taken id":         ask(`"fields":[` + field("callback_url") + `]`),
		"choice of nothing":      ask(`"fields":[{"id":"a","type":"choice","label":"L"}]`),
		"svg":                    ask(`"image":"` + svg + `"`),
		"svg named png":          ask(`"image":"` + fake + `"`),
		"image address":          ask(`"image":"https://b.example/a.png"`),
		"big image":              ask(`"image":"` + big + `"`),
		"http link":              ask(`"link":{"url":"http://b.example/"}`),
		"script link":            ask(`"link":{"url":"javascript:alert(1)"}`),
		"user in the link":       ask(`"link":{"url":"https://city.example@evil.example/"}`),
		"no state":               ask(`"link":{"url":"https://b.example/","returns":true}`),
		"short state":            ask(`"link":{"url":"https://b.example/?state=` + strings.Repeat("s", 21) + `","returns":true}`),
		"fields and ok":          ask(`"ok":true,"fields":[` + field("a") + `]`),
		"ok and coming back":     ask(`"ok":true,"link":{"url":"https://b.example/?state=` + strings.Repeat("s", 22) + `","returns":true}`),
		"fields and coming back": ask(`"fields":[` + field("a") + `],"link":{"url":"https://b.example/?state=` + strings.Repeat("s", 22) + `","returns":true}`),
	} {
		got := call(t, body)
		if got.Error != "try_later" || got.Ask != nil || got.Problem == "" {
			t.Errorf("%s = %+v", name, got)
		}
		if got.Connection != "v1.keep" {
			t.Errorf("%s lost the connection", name)
		}
	}
}

func TestCancel(t *testing.T) {
	b := newBridge(t, `{}`)
	ebridge.New(nil).Cancel(context.Background(), b.EBridge, "citybank", "c.0", "s1")
	var got map[string]any
	if err := json.Unmarshal(b.request, &got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"service": "citybank", "connection_id": "c.0", "session": "s1", "cancel": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sent %v", got)
	}
}

func TestCall_Ticket(t *testing.T) {
	b := newBridge(t, "")
	big := strings.Repeat("x", 16<<10)
	for name, tc := range map[string]struct {
		field, want string
		problem     bool
	}{
		"none":        {``, "", false},
		"null":        {`,"disconnect_ticket":null`, "", false},
		"a ticket":    {`,"disconnect_ticket":"v1.t"`, "v1.t", false},
		"at 16 KiB":   {`,"disconnect_ticket":"` + big + `"`, big, false},
		"over 16 KiB": {`,"disconnect_ticket":"` + big + `x"`, "", true},
		"a number":    {`,"disconnect_ticket":5`, "", true},
	} {
		b.body = `{"ask":{"id":"q","text":"Wait"},"connection":"v1.c"` + tc.field + `}`
		a, err := ebridge.New(nil).Call(context.Background(), b.EBridge, imports.EBridgeRequest{Service: "citybank"})
		if err != nil || a.Ticket != tc.want || a.Connection != "v1.c" || a.Ask == nil || (a.Problem != "") != tc.problem {
			t.Errorf("%s: %d bytes, problem %q, answer %+v, %v", name, len(a.Ticket), a.Problem, a.Ask, err)
		}
	}
}

// The bank may bill for a connection that Econumo cannot take.
func TestCall_TicketNextToAnOversizedConnection(t *testing.T) {
	b := newBridge(t, "")
	b.body = `{"accounts":[],"disconnect_ticket":"v1.t","connection":"` + strings.Repeat("x", 1<<20+1) + `"}`
	a, err := ebridge.New(nil).Call(context.Background(), b.EBridge, imports.EBridgeRequest{Service: "citybank"})
	if err != nil || a.Error != "try_later" || a.Connection != "" || a.Ticket != "v1.t" || a.Problem == "" {
		t.Fatalf("%+v, %v", a, err)
	}
}

func TestDisconnect(t *testing.T) {
	b := newBridge(t, `{}`)
	send := func() error {
		return ebridge.New(nil).Disconnect(context.Background(), b.EBridge, "plaid", "c.0", "v1.t")
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	if got, want := string(b.request), `{"connection_id":"c.0","service":"plaid","ticket":"v1.t"}`; got != want || b.seen.URL.Path != "/v1/disconnect" || b.seen.Header.Get("Authorization") != "Bearer "+secret {
		t.Fatalf("sent %s to %s", got, b.seen.URL.Path)
	}
	for name, tc := range map[string]struct {
		status  int
		body    string
		refused bool
	}{
		"unsupported":        {200, `{"error":"unsupported"}`, true},
		"try later":          {200, `{"error":"try_later"}`, false},
		"not JSON":           {200, `ok`, false},
		"not an object":      {200, `null`, false},
		"no route":           {404, `{}`, false},
		"another secret":     {401, `{}`, false},
		"an answer of sorts": {200, `{"error":5}`, false},
	} {
		b.status, b.body = tc.status, tc.body
		if err := send(); err == nil || errors.Is(err, imports.ErrTicketRefused) != tc.refused {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCall_BankNamesAreShort(t *testing.T) {
	b := newBridge(t, `{"accounts":[{"id":"A","name":"Checking","currency":"USD","balance":"1","org":{"name":" Lake\u202eside `+strings.Repeat("ї", 200)+`"}}]}`)
	a, err := ebridge.New(nil).Call(context.Background(), b.EBridge, imports.EBridgeRequest{Service: "citybank", BalancesOnly: true})
	if err != nil || a.Accounts == nil {
		t.Fatalf("%+v, %v", a, err)
	}
	if got := a.Accounts.Accounts[0].OrgName; got != "Lakeside "+strings.Repeat("ї", 91) {
		t.Fatalf("org = %q", got)
	}
}

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestComplete_PostsChatCompletionAndReturnsContent(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"rules\":[]}"}}]}`)
	}))
	defer srv.Close()

	c := New(Config{ChatURL: chatURL("", srv.URL+"/v1"), APIKey: "sk-test", Model: "gpt-5-mini"})
	out, err := c.Complete(context.Background(), "user-1", "SYS", "USER", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out != `{"rules":[]}` {
		t.Fatalf("content = %q", out)
	}
	if gotPath != "/v1/chat/completions" || gotAuth != "Bearer sk-test" {
		t.Fatalf("path=%q auth=%q", gotPath, gotAuth)
	}
	if gotBody["model"] != "gpt-5-mini" {
		t.Fatalf("model = %v", gotBody["model"])
	}
	msgs := gotBody["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" || msgs[1].(map[string]any)["content"] != "USER" {
		t.Fatalf("messages = %v", msgs)
	}
	if _, has := gotBody["response_format"]; has {
		t.Fatal("response_format must not be sent without a schema")
	}
	if _, has := gotBody["temperature"]; has {
		t.Fatal("temperature must be omitted (gpt-5/o-series reject any non-default value with a 400)")
	}
}

func TestComplete_KeylessSendsNoAuthorization(t *testing.T) {
	var gotAuth string
	var hasAuth bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, hasAuth = r.Header.Get("Authorization"), len(r.Header.Values("Authorization")) > 0
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	if _, err := New(Config{ChatURL: chatURL("", srv.URL), Model: "llama3"}).Complete(context.Background(), "user-1", "s", "u", nil); err != nil {
		t.Fatal(err)
	}
	if hasAuth || gotAuth != "" {
		t.Fatalf("keyless client sent Authorization %q", gotAuth)
	}
}

func TestComplete_AnthropicPostsMessagesAndReturnsTextBlocks(t *testing.T) {
	for _, tc := range []struct {
		name, prefix, key, system string
	}{
		{"hosted", "/v1", "sk-ant-test", "SYS"},
		{"gateway", "/custom/anthropic/v1/", "gateway-key", "SYS"},
		{"keyless without system", "/v1", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != strings.TrimRight(tc.prefix, "/")+"/messages" {
					t.Errorf("request = %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("x-api-key") != tc.key || r.Header.Get("Authorization") != "" {
					t.Error("Anthropic must use x-api-key, without a bearer")
				}
				if tc.key == "" && len(r.Header.Values("x-api-key")) > 0 {
					t.Error("keyless gateway must not receive an empty x-api-key header")
				}
				if r.Header.Get("anthropic-version") != "2023-06-01" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("headers = %v", r.Header)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if body["model"] != "claude-sonnet-4-6" || body["max_tokens"] != float64(8192) {
					t.Errorf("model/budget = %v", body)
				}
				if tc.system != "" && body["system"] != tc.system {
					t.Errorf("system = %v", body["system"])
				}
				if tc.system == "" && body["system"] != nil {
					t.Error("empty system must be omitted")
				}
				msgs, _ := body["messages"].([]any)
				if len(msgs) != 1 {
					t.Errorf("messages = %v", msgs)
				} else if msg, _ := msgs[0].(map[string]any); msg["role"] != "user" || msg["content"] != "USER" {
					t.Errorf("user message = %v", msg)
				}
				for _, field := range []string{"temperature", "response_format", "output_config", "tools", "stream"} {
					if _, has := body[field]; has {
						t.Errorf("unexpected %s", field)
					}
				}
				_, _ = io.WriteString(w, `{"content":[{"type":"thinking","thinking":"private","text":"ignore"},{"type":"text","text":"{\"rules\":"},{"type":"text","text":"[]}"}],"stop_reason":"end_turn"}`)
			}))
			defer srv.Close()
			c := New(Config{Dialect: "anthropic", ChatURL: chatURL("anthropic", srv.URL+tc.prefix), APIKey: tc.key, Model: "claude-sonnet-4-6"})
			out, err := c.Complete(context.Background(), "user-1", tc.system, "USER", nil)
			if err != nil || out != `{"rules":[]}` {
				t.Fatalf("content = %q, err = %v", out, err)
			}
		})
	}
}

func TestComplete_AnthropicRejectsInvalidOrIncompleteReplies(t *testing.T) {
	for _, body := range []string{
		`not json sk-SECRET`,
		`{"content":[]}`,
		`{"choices":[{"message":{"content":"wrong API"}}]}`,
		`{"content":[{"type":"thinking","thinking":"sk-SECRET"}]}`,
		`{"content":[{"type":"text","text":"  "}]}`,
		`{"content":[{"type":"text","text":42}]}`,
		`{"content":[{"type":"text","text":"sk-SECRET"}],"stop_reason":"max_tokens"}`,
		`{"content":[{"type":"text","text":"sk-SECRET"}],"stop_reason":"refusal"}`,
		`{"content":[{"type":"text","text":"sk-SECRET"}],"stop_reason":"tool_use"}`,
		`{"content":[{"type":"text","text":"sk-SECRET"}],"stop_reason":"pause_turn"}`,
		`{"content":[{"type":"text","text":"sk-SECRET"}],"stop_reason":"model_context_window_exceeded"}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
		out, err := New(Config{Dialect: "anthropic", ChatURL: chatURL("anthropic", srv.URL), APIKey: "sk-SECRET", Model: "m"}).Complete(context.Background(), "u", "s", "u", nil)
		srv.Close()
		if err == nil || out != "" {
			t.Fatalf("body %q: content=%q err=%v", body, out, err)
		}
		if strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("error leaks response body or key: %v", err)
		}
	}
}

func TestComplete_AnthropicDoesNotForwardKeyOnRedirect(t *testing.T) {
	forwarded := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = true
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	_, err := New(Config{Dialect: "anthropic", ChatURL: chatURL("anthropic", srv.URL), APIKey: "sk-test", Model: "m"}).Complete(context.Background(), "u", "s", "u", nil)
	if forwarded || err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("forwarded=%v err=%v", forwarded, err)
	}
}

func TestComplete_ErrorsNeverCarryTheBodyOrKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"bad key sk-test leaked"}}`)
	}))
	defer srv.Close()
	for _, dialect := range []string{"", "anthropic"} {
		_, err := New(Config{Dialect: dialect, ChatURL: chatURL(dialect, srv.URL), APIKey: "sk-test", Model: "m"}).Complete(context.Background(), "user-1", "s", "u", nil)
		if err == nil {
			t.Fatal("expected an error on 401")
		}
		if strings.Contains(err.Error(), "sk-test") || strings.Contains(err.Error(), "leaked") {
			t.Fatalf("error leaks response body or key: %v", err)
		}
		if !strings.Contains(err.Error(), "401") {
			t.Fatalf("error should name the status: %v", err)
		}
	}
}

func TestComplete_MalformedAndEmptyReplies(t *testing.T) {
	for _, body := range []string{`not json`, `{"choices":[]}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
		_, err := New(Config{ChatURL: chatURL("", srv.URL), Model: "m"}).Complete(context.Background(), "user-1", "s", "u", nil)
		srv.Close()
		if err == nil {
			t.Fatalf("body %q: expected an error", body)
		}
	}
}

func TestComplete_SignSuppliesThePerUserBearer(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}))
	defer srv.Close()
	c := New(Config{ChatURL: chatURL("", srv.URL), APIKey: "ignored", Model: "m", Sign: func(uid string) (string, error) { return "tok-for-" + uid, nil }})
	if _, err := c.Complete(context.Background(), "user-7", "s", "u", nil); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer tok-for-user-7" {
		t.Fatalf("Authorization = %q", auth)
	}
}

func TestComplete_SignFailureSendsNothing(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv.Close()
	c := New(Config{ChatURL: chatURL("", srv.URL), Model: "m", Sign: func(string) (string, error) { return "", errors.New("boom") }})
	if _, err := c.Complete(context.Background(), "u", "s", "u", nil); err == nil || called {
		t.Fatalf("err=%v called=%v", err, called)
	}
}

var testSchema = &Schema{Name: "rows", JSON: json.RawMessage(`{"type":"object","properties":{"rows":{"type":"array","items":{"type":"string"}}},"required":["rows"],"additionalProperties":false}`)}

func TestComplete_SendsTheSchemaInEachDialect(t *testing.T) {
	for _, dialect := range []string{"", "econumo", "anthropic"} {
		t.Run("dialect="+dialect, func(t *testing.T) {
			var body map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&body)
				if dialect == "anthropic" {
					_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"{}"}],"stop_reason":"end_turn"}`)
				} else {
					_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{}"}}]}`)
				}
			}))
			defer srv.Close()
			if _, err := New(Config{Dialect: dialect, ChatURL: chatURL(dialect, srv.URL), Model: "m", JSONSchema: true}).Complete(context.Background(), "u", "s", "u", testSchema); err != nil {
				t.Fatal(err)
			}
			var want, got any
			_ = json.Unmarshal(testSchema.JSON, &want)
			if dialect == "anthropic" {
				if _, has := body["response_format"]; has {
					t.Fatal("anthropic must not get response_format")
				}
				format, _ := body["output_config"].(map[string]any)["format"].(map[string]any)
				if format["type"] != "json_schema" {
					t.Fatalf("output_config = %v", body["output_config"])
				}
				got = format["schema"]
			} else {
				if _, has := body["output_config"]; has {
					t.Fatal("chat completions must not get output_config")
				}
				rf, _ := body["response_format"].(map[string]any)
				js, _ := rf["json_schema"].(map[string]any)
				if rf["type"] != "json_schema" || js["name"] != "rows" || js["strict"] != true {
					t.Fatalf("response_format = %v", rf)
				}
				got = js["schema"]
			}
			gb, _ := json.Marshal(got)
			wb, _ := json.Marshal(want)
			if string(gb) != string(wb) {
				t.Fatalf("schema = %s, want %s", gb, wb)
			}
		})
	}
}

func TestComplete_A400ToASchemaRetriesWithoutAndRemembers(t *testing.T) {
	for _, dialect := range []string{"", "anthropic"} {
		t.Run("dialect="+dialect, func(t *testing.T) {
			var withSchema, without int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				_, rf := body["response_format"]
				_, oc := body["output_config"]
				if rf || oc {
					withSchema++
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				without++
				if dialect == "anthropic" {
					_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
				} else {
					_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
				}
			}))
			defer srv.Close()
			c := New(Config{Dialect: dialect, ChatURL: chatURL(dialect, srv.URL), Model: "m", JSONSchema: true})
			for i := 0; i < 2; i++ {
				out, err := c.Complete(context.Background(), "u", "s", "u", testSchema)
				if err != nil || out != "ok" {
					t.Fatalf("call %d: out=%q err=%v", i, out, err)
				}
			}
			if withSchema != 1 || without != 2 {
				t.Fatalf("with schema %d, without %d; want 1 and 2", withSchema, without)
			}
		})
	}
}

func TestCompleteOnce_A400ToASchemaIsNotRetried(t *testing.T) {
	var withSchema, without int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, rf := body["response_format"]; rf {
			withSchema++
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		without++
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	c := New(Config{ChatURL: chatURL("", srv.URL), Model: "m", JSONSchema: true})
	_, err := c.CompleteOnce(context.Background(), "u", "s", "u", testSchema)
	var he *HTTPError
	if !errors.Is(err, ErrSchemaRejected) || !errors.As(err, &he) || he.StatusCode != http.StatusBadRequest {
		t.Fatalf("err = %v", err)
	}
	if withSchema != 1 || without != 0 || !c.noSchema.Load() {
		t.Fatalf("with schema %d, without %d, noSchema %v", withSchema, without, c.noSchema.Load())
	}
	// the caller's own retry, and every later call, goes without a schema
	if out, err := c.CompleteOnce(context.Background(), "u", "s", "u", testSchema); err != nil || out != "ok" || without != 1 || withSchema != 1 {
		t.Fatalf("retry: out=%q err=%v with=%d without=%d", out, err, withSchema, without)
	}
}

func TestComplete_A400WithoutASchemaIsNotRetried(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	c := New(Config{ChatURL: chatURL("", srv.URL), Model: "m"})
	if _, err := c.Complete(context.Background(), "u", "s", "u", nil); err == nil || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	// a 400 that is not about a schema must not turn schemas off
	if c.noSchema.Load() {
		t.Fatal("noSchema set by a schema-less 400")
	}
}

func TestComplete_OtherErrorsToASchemaKeepSchemas(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := New(Config{ChatURL: chatURL("", srv.URL), Model: "m", JSONSchema: true})
	if _, err := c.Complete(context.Background(), "u", "s", "u", testSchema); err == nil || calls != 1 || c.noSchema.Load() {
		t.Fatalf("err=%v calls=%d noSchema=%v", err, calls, c.noSchema.Load())
	}
}

func TestSchemaCheck(t *testing.T) {
	if err := testSchema.Check(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]}`,
		`{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a"],"additionalProperties":false}`,
		`{"type":"object","properties":{"a":{"type":"array","items":{"type":"object","properties":{},"required":[]}}},"required":["a"],"additionalProperties":false}`,
		`{"type":"object","properties":{"a":{"type":"string","maxLength":3}},"required":["a"],"additionalProperties":false}`,
		`{"anyOf":[{"type":"string"},{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]}]}`,
		`{"type":"object","properties":{"a":{"$ref":"#/$defs/d"}},"required":["a"],"additionalProperties":false,"$defs":{"d":{"type":"string","pattern":"x"}}}`,
		`not json`,
	} {
		if err := (Schema{Name: "x", JSON: json.RawMessage(bad)}).Check(); err == nil {
			t.Fatalf("%s: expected an error", bad)
		}
	}
}

func TestComplete_WithoutTheJSONFlagNoSchemaIsSent(t *testing.T) {
	for _, dialect := range []string{"", "econumo", "anthropic"} {
		var body map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&body)
			if dialect == "anthropic" {
				_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"{}"}],"stop_reason":"end_turn"}`)
			} else {
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{}"}}]}`)
			}
		}))
		_, err := New(Config{Dialect: dialect, ChatURL: chatURL(dialect, srv.URL), Model: "m"}).Complete(context.Background(), "u", "s", "u", testSchema)
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"response_format", "output_config"} {
			if _, has := body[field]; has {
				t.Fatalf("dialect %q: %s sent without json=1", dialect, field)
			}
		}
	}
}

func TestComplete_NonSuccessIsAnHTTPErrorWithoutBody(t *testing.T) {
	for _, code := range []int{401, 429, 500} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `secret-body sk-test`)
		}))
		for _, dialect := range []string{"", "anthropic"} {
			_, err := New(Config{Dialect: dialect, ChatURL: chatURL(dialect, srv.URL), APIKey: "sk-test", Model: "m"}).Complete(context.Background(), "u", "s", "u", nil)
			var he *HTTPError
			if !errors.As(err, &he) || he.StatusCode != code {
				t.Fatalf("code %d dialect %q: err = %v", code, dialect, err)
			}
			if strings.Contains(err.Error(), "secret-body") || strings.Contains(err.Error(), "sk-test") {
				t.Fatalf("error leaks: %v", err)
			}
		}
		srv.Close()
	}
}

func TestComplete_UnusableRepliesAreResponseErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `not json`)
	}))
	defer srv.Close()
	_, err := New(Config{ChatURL: chatURL("", srv.URL), Model: "m"}).Complete(context.Background(), "u", "s", "u", nil)
	if !errors.Is(err, ErrMalformedResponse) {
		t.Fatalf("err = %v", err)
	}
}

func TestLogAttrs(t *testing.T) {
	got := LogAttrs(&HTTPError{StatusCode: 429, Dialect: "openai"})
	if len(got) != 4 || got[0] != "err_type" || got[1] != "*ai.HTTPError" || got[3] != 429 {
		t.Fatalf("attrs = %v", got)
	}
	got = LogAttrs(fmt.Errorf("ai: request failed: %w", context.DeadlineExceeded))
	if len(got) != 2 || got[1] == "*fmt.wrapError" {
		t.Fatalf("attrs = %v", got)
	}
}

// transportFailure calls an endpoint that gives no answer, with no proxy in
// the way, and returns the error and its log attributes.
func transportFailure(t *testing.T, ctx context.Context, endpoint string) (error, []any) {
	t.Helper()
	c := New(Config{ChatURL: chatURL("", endpoint), APIKey: "sk-SECRET", Model: "m"})
	c.http.Transport = &http.Transport{}
	_, err := c.Complete(ctx, "u", "s", "u", nil)
	var te *TransportError
	if !errors.As(err, &te) {
		t.Fatalf("err = %T %v", err, err)
	}
	if msg := err.Error(); strings.Contains(msg, "sk-SECRET") || strings.Contains(msg, endpoint) || strings.Contains(msg, "://") {
		t.Fatalf("error text leaks the endpoint: %q", msg)
	}
	return err, LogAttrs(err)
}

func TestLogAttrs_TransportFailureCause(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + ln.Addr().String() + "/v1?key=sk-SECRET"
	_ = ln.Close()
	if _, got := transportFailure(t, context.Background(), closed); got[1] != "*ai.TransportError" || got[3] != "connection_refused" {
		t.Fatalf("refused: attrs = %v", got)
	}

	if _, got := transportFailure(t, context.Background(), "http://sk-SECRET@econumo-test.invalid/v1"); got[3] != "dns" {
		t.Fatalf("dns: attrs = %v", got)
	}

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, got := transportFailure(t, ctx, srv.URL); got[3] != "timeout" || got[1] == "*ai.TransportError" {
		t.Fatalf("timeout: attrs = %v", got)
	}
}

func chatURL(dialect, base string) string {
	if dialect == "anthropic" {
		return strings.TrimRight(base, "/") + "/messages"
	}
	return strings.TrimRight(base, "/") + "/chat/completions"
}

var testStrictSchema = &Schema{Name: "app_reply", JSON: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)}

func anthropicReply(text, stop string) string {
	b, _ := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": stop})
	return string(b)
}

func TestAskStrict_SendsTheSchemaAndTheTokenCap(t *testing.T) {
	for _, tc := range []struct {
		dialect   string
		cap, want int
	}{
		{"openai", 4096, 4096},
		{"anthropic", 4096, 4096},
		{"anthropic", 20000, anthropicMaxTokens},
	} {
		t.Run(fmt.Sprintf("%s/%d", tc.dialect, tc.cap), func(t *testing.T) {
			var got map[string]any
			var mu sync.Mutex
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				_ = json.NewDecoder(r.Body).Decode(&got)
				mu.Unlock()
				if tc.dialect == "anthropic" {
					_, _ = io.WriteString(w, anthropicReply(`{"ok":true}`, "end_turn"))
					return
				}
				_, _ = io.WriteString(w, okReply(`{"ok":true}`, "stop"))
			}))
			defer srv.Close()
			c := New(Config{Dialect: tc.dialect, ChatURL: chatURL(tc.dialect, srv.URL), Model: "m", JSONSchema: true})
			out, err := c.AskStrict(context.Background(), "u", "SYS", "USER", testStrictSchema, tc.cap)
			if err != nil || out != `{"ok":true}` {
				t.Fatalf("out=%q err=%v", out, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if got["max_tokens"] != float64(tc.want) {
				t.Fatalf("max_tokens = %v, want %d", got["max_tokens"], tc.want)
			}
			if tc.dialect == "anthropic" {
				schema := got["output_config"].(map[string]any)["format"].(map[string]any)["schema"]
				if schema == nil {
					t.Fatalf("no schema in %v", got)
				}
				return
			}
			rf := got["response_format"].(map[string]any)["json_schema"].(map[string]any)
			if rf["name"] != "app_reply" || rf["strict"] != true || rf["schema"] == nil {
				t.Fatalf("response_format = %v", rf)
			}
		})
	}
}

func TestAskStrict_SystemAndCapOnTheWire(t *testing.T) {
	for _, tc := range []struct {
		dialect, system string
		cap             int
	}{
		{"openai", "", 100},
		{"openai", "SYS", 100},
		{"openai", "SYS", -5},
		{"anthropic", "", 100},
		{"anthropic", "SYS", 100},
		{"anthropic", "SYS", -5},
	} {
		t.Run(fmt.Sprintf("%s/%q/%d", tc.dialect, tc.system, tc.cap), func(t *testing.T) {
			var got map[string]any
			var mu sync.Mutex
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				_ = json.NewDecoder(r.Body).Decode(&got)
				mu.Unlock()
				if tc.dialect == "anthropic" {
					_, _ = io.WriteString(w, anthropicReply("hi", "end_turn"))
					return
				}
				_, _ = io.WriteString(w, okReply("hi", "stop"))
			}))
			defer srv.Close()
			c := New(Config{Dialect: tc.dialect, ChatURL: chatURL(tc.dialect, srv.URL), Model: "m"})
			if out, err := c.AskStrict(context.Background(), "u", tc.system, "USER", nil, tc.cap); err != nil || out != "hi" {
				t.Fatalf("out=%q err=%v", out, err)
			}
			mu.Lock()
			defer mu.Unlock()
			messages, _ := got["messages"].([]any)
			if tc.dialect == "anthropic" {
				if sys, has := got["system"]; (tc.system == "") == has || (has && sys != tc.system) {
					t.Fatalf("system = %v", got["system"])
				}
				if len(messages) != 1 || messages[0].(map[string]any)["role"] != "user" {
					t.Fatalf("messages = %v", messages)
				}
				want := float64(anthropicMaxTokens)
				if tc.cap > 0 {
					want = float64(min(tc.cap, anthropicMaxTokens))
				}
				if got["max_tokens"] != want {
					t.Fatalf("max_tokens = %v, want %v", got["max_tokens"], want)
				}
				return
			}
			var roles []string
			for _, m := range messages {
				roles = append(roles, m.(map[string]any)["role"].(string))
			}
			want := []string{"system", "user"}
			if tc.system == "" {
				want = []string{"user"}
			}
			if !slices.Equal(roles, want) {
				t.Fatalf("roles = %v, want %v", roles, want)
			}
			if mt, has := got["max_tokens"]; (tc.cap > 0) != has || (has && mt != float64(tc.cap)) {
				t.Fatalf("max_tokens = %v", mt)
			}
		})
	}
}

func TestAskStrict_SchemaWithJSONOffIsRefusedUnsent(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, okReply("x", "stop"))
	}))
	defer srv.Close()
	c := New(Config{ChatURL: chatURL("", srv.URL), Model: "m"})
	if _, err := c.AskStrict(context.Background(), "u", "s", "u", testStrictSchema, 100); !errors.Is(err, ErrSchemaUnsupported) {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("requests = %d", calls.Load())
	}
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestAskStrict_RejectedSchemaIsNotSticky(t *testing.T) {
	logs := captureLogs(t)
	var mu sync.Mutex
	var withSchema []bool
	var reject atomic.Bool
	reject.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, has := body["response_format"]
		mu.Lock()
		withSchema = append(withSchema, has)
		mu.Unlock()
		if reject.Load() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, okReply(`{"ok":true}`, "stop"))
	}))
	defer srv.Close()
	c := New(Config{ChatURL: chatURL("", srv.URL), Model: "m", JSONSchema: true})
	_, err := c.AskStrict(context.Background(), "u", "s", "u", testStrictSchema, 100)
	var he *HTTPError
	if !errors.Is(err, ErrSchemaRejected) || !errors.As(err, &he) || he.StatusCode != 400 {
		t.Fatalf("err = %v", err)
	}
	_, _ = c.AskStrict(context.Background(), "u", "s", "u", testStrictSchema, 100)
	reject.Store(false)
	if _, err := c.CompleteOnce(context.Background(), "u", "s", "u", testStrictSchema); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(withSchema) != 3 || !withSchema[0] || !withSchema[1] || !withSchema[2] {
		t.Fatalf("schema sent = %v", withSchema)
	}
	if c.noSchema.Load() {
		t.Fatal("AskStrict set the sticky flag")
	}
	if logs.Len() != 0 {
		t.Fatalf("logged: %q", logs.String())
	}
}

func TestAskStrict_IgnoresTheStickyFlag(t *testing.T) {
	var mu sync.Mutex
	var withSchema []bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, has := body["response_format"]
		mu.Lock()
		withSchema = append(withSchema, has)
		first := len(withSchema) == 1
		mu.Unlock()
		if first {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, okReply(`{"ok":true}`, "stop"))
	}))
	defer srv.Close()
	logs := captureLogs(t)
	c := New(Config{ChatURL: chatURL("", srv.URL), Model: "m", JSONSchema: true})
	if _, err := c.CompleteOnce(context.Background(), "u", "s", "u", testStrictSchema); !errors.Is(err, ErrSchemaRejected) || !c.noSchema.Load() {
		t.Fatalf("setup: err=%v noSchema=%v", err, c.noSchema.Load())
	}
	if _, err := c.AskStrict(context.Background(), "u", "s", "u", testStrictSchema, 100); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(withSchema) != 2 || !withSchema[1] {
		t.Fatalf("schema sent = %v", withSchema)
	}
	if n := strings.Count(logs.String(), "ai endpoint rejects reply schemas"); n != 1 {
		t.Fatalf("logged the switch-off %d times, want once (CompleteOnce only): %q", n, logs.String())
	}
}

func TestAskStrict_UnusableReplies(t *testing.T) {
	type tc struct {
		name, dialect, body string
		want                error
		content             string
	}
	cases := []tc{
		{"openai blank", "openai", okReply("  ", "stop"), ErrEmptyResponse, ""},
		{"openai no choices", "openai", `{"choices":[]}`, ErrEmptyResponse, ""},
		{"openai malformed", "openai", `{"choices":`, ErrMalformedResponse, ""},
		{"openai stop", "openai", okReply("hi", "stop"), nil, "hi"},
		{"openai no finish_reason", "openai", `{"choices":[{"message":{"content":"hi"}}]}`, nil, "hi"},
		{"openai empty finish_reason", "openai", okReply("hi", ""), nil, "hi"},
		{"anthropic blank", "anthropic", anthropicReply(" ", "end_turn"), ErrEmptyResponse, ""},
		{"anthropic malformed", "anthropic", `{"content":`, ErrMalformedResponse, ""},
		{"anthropic end_turn", "anthropic", anthropicReply("hi", "end_turn"), nil, "hi"},
		{"anthropic stop_sequence", "anthropic", anthropicReply("hi", "stop_sequence"), nil, "hi"},
		{"anthropic no stop_reason", "anthropic", anthropicReply("hi", ""), ErrIncompleteResponse, ""},
	}
	for _, r := range []string{"length", "content_filter", "tool_calls", "error", "max_tokens", "refusal", "whatever"} {
		cases = append(cases,
			tc{"openai " + r, "openai", okReply("hi", r), ErrIncompleteResponse, ""},
			tc{"anthropic " + r, "anthropic", anthropicReply("hi", r), ErrIncompleteResponse, ""})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()
			out, err := New(Config{Dialect: c.dialect, ChatURL: chatURL(c.dialect, srv.URL), Model: "m"}).AskStrict(context.Background(), "u", "s", "u", nil, 100)
			if !errors.Is(err, c.want) || out != c.content {
				t.Fatalf("out=%q err=%v, want %q %v", out, err, c.content, c.want)
			}
		})
	}
}

func TestCompleteOnce_KeepsTheContentOfALengthReply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, okReply("partial", "length"))
	}))
	defer srv.Close()
	out, err := New(Config{ChatURL: chatURL("", srv.URL), Model: "m"}).CompleteOnce(context.Background(), "u", "s", "u", nil)
	if err != nil || out != "partial" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestAskStrict_OneRequest(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		sleep  bool
	}{{"200", 200, false}, {"400", 400, false}, {"500", 500, false}, {"timeout", 200, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if tc.sleep {
					<-release
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, okReply("hi", "stop"))
			}))
			defer srv.Close()
			defer close(release)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if tc.sleep {
				ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
			}
			defer cancel()
			logs := captureLogs(t)
			c := New(Config{ChatURL: chatURL("", srv.URL), Model: "m", JSONSchema: true})
			_, err := c.AskStrict(ctx, "u", "s", "u", testStrictSchema, 100)
			if (tc.status == 200 && !tc.sleep) != (err == nil) {
				t.Fatalf("err = %v", err)
			}
			if calls.Load() != 1 {
				t.Fatalf("requests = %d", calls.Load())
			}
			if logs.Len() != 0 {
				t.Fatalf("logged: %q", logs.String())
			}
		})
	}
}

func TestNoRedirect(t *testing.T) {
	for _, tc := range []struct {
		name       string
		noRedirect bool
	}{{"on", true}, {"off", false}} {
		t.Run(tc.name, func(t *testing.T) {
			var forwarded atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				forwarded.Add(1)
				if strings.HasSuffix(r.URL.Path, "/decisions") {
					_, _ = io.WriteString(w, `{"answers":{}}`)
					return
				}
				_, _ = io.WriteString(w, okReply("hi", "stop"))
			}))
			defer target.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
			}))
			defer srv.Close()
			c := New(Config{ChatURL: chatURL("", srv.URL), DecisionsURL: srv.URL + "/decisions", DecisionModel: "d", Model: "m", NoRedirect: tc.noRedirect})
			_, chatErr := c.AskStrict(context.Background(), "u", "s", "u", nil, 100)
			_, decideErr := c.Decide(context.Background(), "u", DecisionRequest{Questions: map[string]Question{"q": {Type: QuestionNoul, Instructions: "i"}}})
			if !tc.noRedirect {
				if chatErr != nil || decideErr != nil || forwarded.Load() != 2 {
					t.Fatalf("chat=%v decide=%v forwarded=%d", chatErr, decideErr, forwarded.Load())
				}
				return
			}
			for _, err := range []error{chatErr, decideErr} {
				var he *HTTPError
				if !errors.As(err, &he) || he.StatusCode != http.StatusTemporaryRedirect {
					t.Fatalf("err = %v", err)
				}
			}
			if forwarded.Load() != 0 {
				t.Fatalf("redirect target got %d requests", forwarded.Load())
			}
		})
	}
}

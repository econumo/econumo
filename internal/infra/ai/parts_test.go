package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

var testPartsSchema = &Schema{Name: "statement", JSON: json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)}

func okReply(content, finish string) string {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}, "finish_reason": finish}}})
	return string(b)
}

func TestCompleteParts_Body(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, okReply("hi", "stop"))
	}))
	defer srv.Close()
	c := New(Config{ChatURL: srv.URL, Model: "m", JSONSchema: true, Sign: func(u string) (string, error) { return "tok-" + u, nil }})
	parts := []Part{
		{Text: "read this"},
		{FileName: "s.pdf", FileData: "data:application/pdf;base64,AAAA"},
		{ImageURL: "data:image/png;base64,BBBB"},
	}
	rep, err := c.CompleteParts(context.Background(), "u1", "sys", parts, testPartsSchema, CallOptions{MaxTokens: 1000, PDFEngine: "mistral-ocr"})
	if err != nil || rep.Content != "hi" {
		t.Fatalf("got %+v, %v", rep, err)
	}
	if auth != "Bearer tok-u1" {
		t.Fatalf("auth = %q", auth)
	}
	if got["max_tokens"] != float64(1000) {
		t.Fatalf("max_tokens = %v", got["max_tokens"])
	}
	if tr, ok := got["transforms"].([]any); !ok || len(tr) != 0 {
		t.Fatalf("transforms = %v", got["transforms"])
	}
	plugins := got["plugins"].([]any)
	p := plugins[0].(map[string]any)
	if p["id"] != "file-parser" || p["pdf"].(map[string]any)["engine"] != "mistral-ocr" {
		t.Fatalf("plugins = %v", plugins)
	}
	rf := got["response_format"].(map[string]any)
	if rf["json_schema"].(map[string]any)["name"] != "statement" {
		t.Fatalf("response_format = %v", rf)
	}
	msgs := got["messages"].([]any)
	if msgs[0].(map[string]any)["role"] != "system" || msgs[0].(map[string]any)["content"] != "sys" {
		t.Fatalf("system = %v", msgs[0])
	}
	content := msgs[1].(map[string]any)["content"].([]any)
	if len(content) != 3 {
		t.Fatalf("content = %v", content)
	}
	if c0 := content[0].(map[string]any); c0["type"] != "text" || c0["text"] != "read this" {
		t.Fatalf("text part = %v", c0)
	}
	c1 := content[1].(map[string]any)
	f := c1["file"].(map[string]any)
	if c1["type"] != "file" || f["filename"] != "s.pdf" || f["file_data"] != "data:application/pdf;base64,AAAA" {
		t.Fatalf("file part = %v", c1)
	}
	c2 := content[2].(map[string]any)
	if c2["type"] != "image_url" || c2["image_url"].(map[string]any)["url"] != "data:image/png;base64,BBBB" {
		t.Fatalf("image part = %v", c2)
	}
}

func TestCompleteParts_OmitsOptionalFields(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, okReply("hi", ""))
	}))
	defer srv.Close()
	c := New(Config{ChatURL: srv.URL, Model: "m"})
	if _, err := c.CompleteParts(context.Background(), "u", "s", []Part{{Text: "x"}}, testPartsSchema, CallOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"max_tokens", "plugins", "response_format"} {
		if _, has := got[k]; has {
			t.Errorf("%s sent", k)
		}
	}
	if _, has := got["transforms"]; !has {
		t.Error("transforms missing")
	}
}

func TestCompleteParts_FinishReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, okReply("cut", "length"))
	}))
	defer srv.Close()
	rep, err := New(Config{ChatURL: srv.URL}).CompleteParts(context.Background(), "u", "s", []Part{{Text: "x"}}, nil, CallOptions{})
	if err != nil || rep.Content != "cut" || rep.FinishReason != "length" {
		t.Fatalf("got %+v, %v", rep, err)
	}
}

func TestCompleteParts_Anthropic(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	_, err := New(Config{Dialect: "anthropic", ChatURL: srv.URL}).CompleteParts(context.Background(), "u", "s", []Part{{Text: "x"}}, nil, CallOptions{})
	if !errors.Is(err, ErrPartsUnsupported) || hits.Load() != 0 {
		t.Fatalf("err = %v, hits = %d", err, hits.Load())
	}
}

func TestCompleteParts_NoRetryNoSharedFlag(t *testing.T) {
	var hits atomic.Int32
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		lastBody = nil
		_ = json.NewDecoder(r.Body).Decode(&lastBody)
		_, _ = io.WriteString(w, okReply("ok", "stop"))
	}))
	defer srv.Close()
	c := New(Config{ChatURL: srv.URL, JSONSchema: true})
	_, err := c.CompleteParts(context.Background(), "u", "s", []Part{{Text: "x"}}, testPartsSchema, CallOptions{})
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != 400 || hits.Load() != 1 {
		t.Fatalf("err = %v, hits = %d", err, hits.Load())
	}
	if _, err := c.Complete(context.Background(), "u", "s", "x", testPartsSchema); err != nil {
		t.Fatal(err)
	}
	if _, has := lastBody["response_format"]; !has {
		t.Fatal("Complete lost its schema after a CompleteParts 400")
	}
}

func TestCompleteParts_NoRedirect(t *testing.T) {
	var second atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { second.Add(1) }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	_, err := New(Config{ChatURL: srv.URL, APIKey: "k"}).CompleteParts(context.Background(), "u", "s", []Part{{Text: "x"}}, nil, CallOptions{})
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != 307 || second.Load() != 0 {
		t.Fatalf("err = %v, second = %d", err, second.Load())
	}
}

func TestCompleteParts_LargeAnnotations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"small","annotations":["`+strings.Repeat("a", 3<<20)+`"]},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	rep, err := New(Config{ChatURL: srv.URL}).CompleteParts(context.Background(), "u", "s", []Part{{Text: "x"}}, nil, CallOptions{})
	if err != nil || rep.Content != "small" {
		t.Fatalf("got %+v, %v", rep, err)
	}
}

func TestCompleteParts_Oversize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"`+strings.Repeat("a", 17<<20)+`"}}]}`)
	}))
	defer srv.Close()
	_, err := New(Config{ChatURL: srv.URL}).CompleteParts(context.Background(), "u", "s", []Part{{Text: "x"}}, nil, CallOptions{})
	if !errors.Is(err, ErrMalformedResponse) {
		t.Fatalf("err = %v", err)
	}
}

func TestCompleteParts_HTTPErrorText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = io.WriteString(w, "MARKER")
	}))
	defer srv.Close()
	_, err := New(Config{ChatURL: srv.URL}).CompleteParts(context.Background(), "u", "s", []Part{{Text: "x"}}, nil, CallOptions{})
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != 500 || strings.Contains(err.Error(), "MARKER") {
		t.Fatalf("err = %v", err)
	}
}

func TestCompleteParts_EmptyChoices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, `{"choices":[]}`) }))
	defer srv.Close()
	_, err := New(Config{ChatURL: srv.URL}).CompleteParts(context.Background(), "u", "s", []Part{{Text: "x"}}, nil, CallOptions{})
	if !errors.Is(err, ErrEmptyResponse) {
		t.Fatalf("err = %v", err)
	}
}

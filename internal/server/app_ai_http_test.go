package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/web/middleware"
)

// aiRigProvider answers both app AI calls and counts them.
type aiRigProvider struct {
	mu    sync.Mutex
	calls int
	err   error
	// wait makes a call block until its context ends.
	wait bool
}

func (p *aiRigProvider) start() (error, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return p.err, p.wait
}

func (p *aiRigProvider) n() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *aiRigProvider) set(err error, wait bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err, p.wait = err, wait
}

func (p *aiRigProvider) AskStrict(ctx context.Context, _, _, _ string, schema *ai.Schema, _ int) (string, error) {
	err, wait := p.start()
	if wait {
		<-ctx.Done()
		return "", &ai.TransportError{Op: "request", Err: ctx.Err()}
	}
	if err != nil {
		return "", err
	}
	if schema != nil {
		return `{"ok":true}`, nil
	}
	return "hello", nil
}

func (p *aiRigProvider) Decide(ctx context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	err, wait := p.start()
	if wait {
		<-ctx.Done()
		return nil, &ai.TransportError{Op: "request", Err: ctx.Err()}
	}
	if err != nil {
		return nil, err
	}
	out := map[string]ai.Answer{}
	for id := range req.Questions {
		out[id] = ai.Answer{Type: ai.QuestionNoul, Noul: 0.9, HasNoul: true, Confidence: 0.5}
	}
	return out, nil
}

// aiRig is the real API behind a real HTTP server with a write timeout, the
// Notes app asking for ai and a fake provider.
type aiRig struct {
	*appRig
	provider *aiRigProvider
	srv      *httptest.Server
}

const aiRigWriteTimeout = 2 * time.Second

func newAIRig(t *testing.T) *aiRig {
	t.Helper()
	r := &aiRig{provider: &aiRigProvider{}}
	r.appRig = newAppRig(t, dbtest.New(t), func(_ *config.Config, s *Seams) {
		s.AppAsker, s.AppDecider = r.provider, r.provider
	})
	r.fetcher.setAI(true)
	if _, err := r.auth.RefreshApp(context.Background(), r.notes); err != nil {
		t.Fatal(err)
	}
	r.srv = httptest.NewUnstartedServer(r.h)
	r.srv.Config.WriteTimeout = aiRigWriteTimeout
	r.srv.Start()
	t.Cleanup(r.srv.Close)
	return r
}

// aiToken registers a user, approves Notes with ai and exchanges an app code
// for a token.
func (r *aiRig) aiToken(t *testing.T, email string) string {
	t.Helper()
	r.register(t, email, "ai-password-1")
	session := r.login(t, email, "ai-password-1")
	perms := append(rigPermissions(r.fetcher.writes(), false), "ai")
	if status, out := r.json(t, "POST", "/api/v1/apps/install-app", session, map[string]any{"id": r.notes.String()}); status != 200 {
		t.Fatalf("install-app: %d %v", status, out)
	}
	if status, out := r.json(t, "POST", "/api/v1/apps/approve-app", session, map[string]any{"id": r.notes.String(), "origin": rigNotes,
		"permissions": perms, "grant": []string{"ai"}}); status != 200 {
		t.Fatalf("approve-app: %d %v", status, out)
	}
	status, out := r.json(t, "POST", "/api/v1/apps/issue-app-code", session, r.codeRequest())
	data, _ := out["data"].(map[string]any)
	code, _ := data["code"].(string)
	if status != 200 || code == "" {
		t.Fatalf("issue-app-code: %d %v", status, out)
	}
	status, out = r.token(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {r.notes.String()}, "code": {code},
		"redirect_uri": {rigNotes}, "code_verifier": {rigVerifier}, "resource": {rigAppURL + "/mcp"}})
	access, _ := out["access_token"].(string)
	if status != 200 || access == "" {
		t.Fatalf("token: %d %v", status, out)
	}
	return access
}

type aiReply struct {
	status int
	header http.Header
	body   string
	out    map[string]any
}

// chunked hides a reader's length, so the client sends the body chunked.
type chunked struct{ io.Reader }

func (r *aiRig) post(t *testing.T, path, token string, body io.Reader, header map[string]string) aiReply {
	t.Helper()
	req, err := http.NewRequest("POST", r.srv.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := r.srv.Client().Do(req)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return aiReply{status: res.StatusCode, header: res.Header, body: string(raw), out: out}
}

func (r *aiRig) postString(t *testing.T, path, token, body string) aiReply {
	t.Helper()
	return r.post(t, path, token, strings.NewReader(body), nil)
}

func (a aiReply) code() string {
	c, _ := a.out["messageCode"].(string)
	return c
}

func wantAIReply(t *testing.T, label string, a aiReply, status int, code string) {
	t.Helper()
	if a.status != status || a.code() != code {
		t.Fatalf("%s: %d %s, want %d %q", label, a.status, a.body, status, code)
	}
}

const (
	aiAskBody    = `{"prompt":"p"}`
	aiDecideBody = `{"questions":{"q":{"type":"yesno","instructions":"i","criteria":{"true":"t","false":"f"}}}}`
)

// padInside grows a JSON object to n bytes with whitespace before its
// closing brace.
func padInside(body string, n int) string {
	return body[:len(body)-1] + strings.Repeat(" ", n-len(body)) + "}"
}

func TestAppAI_BodyCap(t *testing.T) {
	r := newAIRig(t)
	token := r.aiToken(t, "cap@example.test")
	for _, c := range []struct {
		path, body string
		max        int
	}{
		{middleware.AppAskAIPath, aiAskBody, model.AskAIBodyMax},
		{middleware.AppDecideAIPath, aiDecideBody, model.AIDecisionBodyMax},
	} {
		tooLarge := func(label string, a aiReply) {
			t.Helper()
			errors, _ := a.out["errors"].(map[string]any)
			body, _ := errors["body"].([]any)
			if a.status != 400 || a.out["message"] != "Form validation error" || len(body) != 1 || body[0] != "The request is too large" {
				t.Fatalf("%s %s: %d %s", c.path, label, a.status, a.body)
			}
		}
		wantAIReply(t, c.path+" at the cap", r.postString(t, c.path, token, padInside(c.body, c.max)), 200, "")
		tooLarge("one byte over", r.postString(t, c.path, token, padInside(c.body, c.max+1)))
		tooLarge("trailing whitespace", r.postString(t, c.path, token, c.body+strings.Repeat(" ", c.max+1-len(c.body))))
		wantAIReply(t, c.path+" chunked at the cap", r.post(t, c.path, token, chunked{strings.NewReader(padInside(c.body, c.max))}, nil), 200, "")
		tooLarge("chunked one byte over", r.post(t, c.path, token, chunked{strings.NewReader(padInside(c.body, c.max+1))}, nil))
	}
	if n := r.provider.n(); n != 4 {
		t.Fatalf("the provider was called %d times, want 4", n)
	}
}

// failingBody fails mid-read with a text that would carry the client's address.
type failingBody struct{}

func (failingBody) Read([]byte) (int, error) {
	return 0, errors.New("read tcp 127.0.0.1:8181->203.0.113.7:51234: connection reset by peer")
}

func TestAppAI_BodyReadErrorIsAStaticRefusal(t *testing.T) {
	r := newAIRig(t)
	token := r.aiToken(t, "readerr@example.test")
	logs := captureAILog(t)
	for _, path := range []string{middleware.AppAskAIPath, middleware.AppDecideAIPath} {
		req := httptest.NewRequest("POST", path, failingBody{})
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		fields, _ := out["errors"].(map[string]any)
		if rec.Code != 400 || fields["body"] == nil || strings.Contains(rec.Body.String(), "203.0.113.7") {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	got := logs.String()
	if !strings.Contains(got, "status=400") {
		t.Fatalf("the access lines were not captured: %q", got)
	}
	if strings.Contains(got, "203.0.113.7") || strings.Contains(got, "connection reset") {
		t.Fatalf("the log holds the read error: %q", got)
	}
	if n := r.provider.n(); n != 0 {
		t.Fatalf("the provider was called %d times", n)
	}
}

func TestAppAI_MalformedBodyIsCharged(t *testing.T) {
	r := newAIRig(t)
	token := r.aiToken(t, "malformed@example.test")
	a := r.postString(t, middleware.AppAskAIPath, token, `{"prompt": nope}`)
	if a.status != 400 || a.out["message"] != "Request body is not valid JSON." {
		t.Fatalf("%d %s", a.status, a.body)
	}
	for i := range 19 {
		wantAIReply(t, "call "+string(rune('a'+i)), r.postString(t, middleware.AppDecideAIPath, token, aiDecideBody), 200, "")
	}
	a = r.postString(t, middleware.AppAskAIPath, token, aiAskBody)
	if a.status != http.StatusTooManyRequests || a.header.Get("Retry-After") == "" {
		t.Fatalf("the 21st call: %d %s %v", a.status, a.body, a.header)
	}
}

func TestAppAI_WrongOriginChargesNothing(t *testing.T) {
	r := newAIRig(t)
	token := r.aiToken(t, "origin@example.test")
	for range 21 {
		a := r.post(t, middleware.AppAskAIPath, token, strings.NewReader(aiAskBody), map[string]string{"Origin": "https://evil.example.test"})
		if a.status != 401 || a.out["message"] != "Invalid access token" {
			t.Fatalf("%d %s", a.status, a.body)
		}
	}
	wantAIReply(t, "from the app's origin", r.post(t, middleware.AppAskAIPath, token, strings.NewReader(aiAskBody), map[string]string{"Origin": rigNotes}), 200, "")
	if n := r.provider.n(); n != 1 {
		t.Fatalf("the provider was called %d times", n)
	}
}

func TestAppAI_IdempotencyKeyIsIgnored(t *testing.T) {
	r := newAIRig(t)
	token := r.aiToken(t, "idem@example.test")
	key := map[string]string{"Idempotency-Key": "01890a5d-ac96-774b-bcce-b302099a8057"}
	for i := range 2 {
		a := r.post(t, middleware.AppAskAIPath, token, strings.NewReader(aiAskBody), key)
		if a.status != 200 || !strings.Contains(a.body, `"text":"hello"`) {
			t.Fatalf("call %d: %d %s", i+1, a.status, a.body)
		}
	}
	if n := r.provider.n(); n != 2 {
		t.Fatalf("the provider was called %d times, want 2", n)
	}
}

// slowBody yields its bytes only after a pause, as a slow upload does.
type slowBody struct {
	pause time.Duration
	r     io.Reader
	slept bool
}

func (b *slowBody) Read(p []byte) (int, error) {
	if !b.slept {
		time.Sleep(b.pause)
		b.slept = true
	}
	return b.r.Read(p)
}

// The server's write deadline runs from the request's headers; a slow upload
// followed by the provider's whole deadline outlasts it, and the answer still
// arrives.
func TestAppAI_SlowUploadThenTimeoutStillAnswers(t *testing.T) {
	r := newAIRig(t)
	token := r.aiToken(t, "slow@example.test")
	r.auth.SetAppAIDeadlines(aiRigWriteTimeout, aiRigWriteTimeout)
	r.provider.set(nil, true)
	for _, c := range []struct{ path, body string }{{middleware.AppAskAIPath, aiAskBody}, {middleware.AppDecideAIPath, aiDecideBody}} {
		a := r.post(t, c.path, token, chunked{&slowBody{pause: aiRigWriteTimeout / 2, r: strings.NewReader(c.body)}}, nil)
		wantAIReply(t, c.path, a, 400, errs.CodeAuthServerAppAIFailed)
	}
}

func captureAILog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestAppAI_LogHoldsNoContent(t *testing.T) {
	r := newAIRig(t)
	token := r.aiToken(t, "log@example.test")
	markers := []string{"SYSTEMMARKER", "PROMPTMARKER", "NAMEMARKER", "PROPMARKER", "STATEMARKER", "INSTRMARKER", "CRITMARKER"}
	offSubset := `{"system":"SYSTEMMARKER","prompt":"PROMPTMARKER","schema":{"name":"NAMEMARKER","json":{"type":"object",` +
		`"properties":{"PROPMARKER":{"type":"string","maxLength":3}},"required":["PROPMARKER"],"additionalProperties":false}}}`
	closed := `{"system":"SYSTEMMARKER","prompt":"PROMPTMARKER","schema":{"name":"NAMEMARKER","json":{"type":"object",` +
		`"properties":{"PROPMARKER":{"type":"string"}},"required":["PROPMARKER"],"additionalProperties":false}}}`
	decision := `{"state":{"STATEMARKER":1},"questions":{"q":{"type":"choice","instructions":"INSTRMARKER","criteria":{"a":"CRITMARKER","b":"b"}}}}`

	logs := captureAILog(t)
	a := r.postString(t, middleware.AppAskAIPath, token, offSubset)
	if a.status != 400 || !strings.Contains(a.body, "NAMEMARKER.PROPMARKER") {
		t.Fatalf("schema off the subset: %d %s", a.status, a.body)
	}
	r.provider.set(&ai.HTTPError{StatusCode: 500, Dialect: "openai"}, false)
	wantAIReply(t, "ask failure", r.postString(t, middleware.AppAskAIPath, token, closed), 400, errs.CodeAuthServerAppAIFailed)
	wantAIReply(t, "decision failure", r.postString(t, middleware.AppDecideAIPath, token, decision), 400, errs.CodeAuthServerAppAIFailed)
	got := logs.String()
	if !strings.Contains(got, "app AI call failed") || !strings.Contains(got, "status=400") {
		t.Fatalf("the failures were not logged: %q", got)
	}
	for _, m := range markers {
		if strings.Contains(got, m) {
			t.Fatalf("the log holds %s: %q", m, got)
		}
	}
}

// Built from the config alone: with a decision model and no chat model only
// decisions are offered, and the app client follows no redirect.
func TestAppAI_ConfiguredClient(t *testing.T) {
	var redirected, decided sync.Map
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Store(r.URL.Path, true)
	}))
	t.Cleanup(target.Close)
	redirect := false
	var mu sync.Mutex
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		moved := redirect
		mu.Unlock()
		if moved {
			http.Redirect(w, r, target.URL+"/elsewhere", http.StatusTemporaryRedirect)
			return
		}
		decided.Store(r.URL.Path, true)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"answers":{"q":{"type":"noul","noul":0.25,"confidence":0.5}}}`)
	}))
	t.Cleanup(provider.Close)

	r := &aiRig{provider: &aiRigProvider{}}
	r.appRig = newAppRig(t, dbtest.New(t), func(c *config.Config, _ *Seams) {
		c.AIDecisionsEnabled, c.AIDecisionsURL, c.AIDecisionModel, c.AIDialect = true, provider.URL+"/decisions", "decider", config.AIDialectOpenRouter
	})
	r.fetcher.setAI(true)
	if _, err := r.auth.RefreshApp(context.Background(), r.notes); err != nil {
		t.Fatal(err)
	}
	r.srv = httptest.NewServer(r.h)
	t.Cleanup(r.srv.Close)
	token := r.aiToken(t, "configured@example.test")

	wantAIReply(t, "ask without a chat model", r.postString(t, middleware.AppAskAIPath, token, aiAskBody), 400, errs.CodeAuthServerAppAIUnavailable)
	a := r.postString(t, middleware.AppDecideAIPath, token, aiDecideBody)
	if a.status != 200 || !strings.Contains(a.body, `"q":{"type":"yesno","value":0.25,"confidence":0.5}`) {
		t.Fatalf("decision: %d %s", a.status, a.body)
	}
	if _, ok := decided.Load("/decisions"); !ok {
		t.Fatal("the decision did not reach the provider")
	}
	mu.Lock()
	redirect = true
	mu.Unlock()
	wantAIReply(t, "redirected decision", r.postString(t, middleware.AppDecideAIPath, token, aiDecideBody), 400, errs.CodeAuthServerAppAIFailed)
	if _, ok := redirected.Load("/elsewhere"); ok {
		t.Fatal("the redirect was followed")
	}
}

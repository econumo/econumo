package mcp_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
)

type fakeSink struct {
	mu     sync.Mutex
	events []activity.Event
	got    chan struct{}
}

func newFakeSink() *fakeSink { return &fakeSink{got: make(chan struct{}, 64)} }

func (s *fakeSink) Record(ev activity.Event) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
	s.got <- struct{}{}
}

func (s *fakeSink) all() []activity.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]activity.Event(nil), s.events...)
}

func (s *fakeSink) only(t *testing.T) activity.Event {
	t.Helper()
	evs := s.all()
	if len(evs) != 1 {
		t.Fatalf("want exactly one event, got %d: %+v", len(evs), evs)
	}
	return evs[0]
}

func (s *fakeSink) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = nil
}

var testAttribution = activity.Attribution{UserID: vo.NewId(), ClientID: vo.NewId(), GrantID: vo.NewId(), AppName: "Test app"}

// attributed stands in for the HTTP middleware and authentication: it installs
// an entry attributed to an OAuth grant, as an admitted /mcp request has.
func attributed(h http.Handler, reserve func() error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, e := activity.With(r.Context())
		e.Attribute(testAttribution, reserve)
		e.Admit()
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}

type actIn struct {
	Mode string `json:"mode"`
}

type actOut struct {
	Ok bool `json:"ok"`
}

var (
	toolStarted = make(chan struct{}, 1)
	toolRelease = make(chan struct{})
)

func registerActivityTools(s *sdk.Server) {
	webmcp.AddTool(s, webmcp.WriteTool("act_write", "Act write", "test tool"),
		webmcp.ToolAction{Subject: activity.SubjectCategory, Verb: activity.VerbArchived},
		func(ctx context.Context, _ *sdk.CallToolRequest, in actIn) (*sdk.CallToolResult, actOut, error) {
			switch in.Mode {
			case "refused":
				return nil, actOut{}, webmcp.MapErr(ctx, errs.NewValidation("Category name must be 3-64 characters"))
			case "failed":
				return nil, actOut{}, webmcp.MapErr(ctx, errors.New("db"))
			case "panic":
				panic("SECRET-MARKER 12.34")
			case "unarchive":
				activity.SetVerb(ctx, activity.VerbUnarchived)
			case "resource":
				activity.ReportResource(ctx, activity.SubjectCategory, vo.MustParseId("01890000-0000-7000-8000-000000000001"))
			case "block":
				toolStarted <- struct{}{}
				<-toolRelease
			}
			return nil, actOut{Ok: true}, nil
		})
	webmcp.AddTool(s, webmcp.ReadOnlyTool("act_read", "Act read", "test tool"),
		webmcp.ToolAction{Subject: activity.SubjectCategory, Verb: activity.VerbRead},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ actIn) (*sdk.CallToolResult, actOut, error) {
			return nil, actOut{Ok: true}, nil
		})
}

func activityServer(t *testing.T, sink activity.Sink, reserve func() error) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(attributed(webmcp.NewHandler(webmcp.Compose(registerActivityTools), sink), reserve))
	t.Cleanup(ts.Close)
	return ts
}

func callTool(name, args string) string {
	return `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
}

func TestToolActivity_OkRefusedFailed(t *testing.T) {
	sink := newFakeSink()
	ts := activityServer(t, sink, nil)
	silenceLogs(t)

	cases := []struct {
		mode string
		want activity.Outcome
	}{{"ok", activity.OutcomeOK}, {"refused", activity.OutcomeRefused}, {"failed", activity.OutcomeFailed}}
	for _, c := range cases {
		sink.reset()
		rpc(t, ts.URL, callTool("act_write", `{"mode":"`+c.mode+`"}`))
		ev := sink.only(t)
		want := activity.Event{Attribution: testAttribution,
			Action:  activity.Action{Subject: activity.SubjectCategory, Verb: activity.VerbArchived, Kind: activity.KindWrite},
			Outcome: c.want}
		if ev != want {
			t.Fatalf("%s: got %+v, want %+v", c.mode, ev, want)
		}
	}

	sink.reset()
	rpc(t, ts.URL, callTool("act_read", `{"mode":"ok"}`))
	if ev := sink.only(t); ev.Action != (activity.Action{Subject: activity.SubjectCategory, Verb: activity.VerbRead, Kind: activity.KindRead}) || ev.Outcome != activity.OutcomeOK {
		t.Fatalf("read tool: %+v", ev)
	}
}

func TestToolActivity_ResourceReported(t *testing.T) {
	sink := newFakeSink()
	ts := activityServer(t, sink, nil)
	rpc(t, ts.URL, callTool("act_write", `{"mode":"resource"}`))
	ev := sink.only(t)
	if ev.ResourceType != activity.SubjectCategory || ev.ResourceID != "01890000-0000-7000-8000-000000000001" {
		t.Fatalf("the call's resource must reach the event, got %+v", ev)
	}
}

func TestToolActivity_PanicRecovered(t *testing.T) {
	sink := newFakeSink()
	ts := activityServer(t, sink, nil)
	logs := captureLogs(t)

	_, out := rpc(t, ts.URL, callTool("act_write", `{"mode":"panic"}`))
	body := string(mustJSON(t, out))
	if !strings.Contains(body, `"isError":true`) || !strings.Contains(body, `{\"message\":\"Internal error\"}`) {
		t.Fatalf("a panic answers the internal error result, got %s", body)
	}
	if strings.Contains(body, "SECRET-MARKER") {
		t.Fatalf("the panic value reached the response: %s", body)
	}
	if ev := sink.only(t); ev.Outcome != activity.OutcomeFailed || ev.Verb != activity.VerbArchived {
		t.Fatalf("a panic is one failed event under the tool's action, got %+v", ev)
	}
	captured := logs.String()
	if !strings.Contains(captured, "mcp tool panic") || !strings.Contains(captured, "err_type=string") ||
		!strings.Contains(captured, "tool=act_write") || !strings.Contains(captured, "stack=") {
		t.Fatalf("the panic log must carry the message, tool, err_type and stack, got %s", captured)
	}
	if strings.Contains(captured, "SECRET-MARKER") || strings.Contains(captured, "12.34") {
		t.Fatalf("the panic value or the arguments reached the log: %s", captured)
	}

	sink.reset()
	rpc(t, ts.URL, callTool("act_write", `{"mode":"ok"}`))
	if ev := sink.only(t); ev.Outcome != activity.OutcomeOK {
		t.Fatalf("the server must keep answering after a panic, got %+v", ev)
	}
}

func TestToolActivity_PanicRecoveredWithoutSink(t *testing.T) {
	silenceLogs(t)
	ts := httptest.NewServer(webmcp.NewHandler(webmcp.Compose(registerActivityTools), nil))
	t.Cleanup(ts.Close)
	_, out := rpc(t, ts.URL, callTool("act_write", `{"mode":"panic"}`))
	if body := string(mustJSON(t, out)); !strings.Contains(body, "Internal error") {
		t.Fatalf("a nil sink keeps the panic recovery, got %s", body)
	}
	_, out = rpc(t, ts.URL, callTool("act_write", `{"mode":"ok"}`))
	if body := string(mustJSON(t, out)); !strings.Contains(body, `"ok":true`) {
		t.Fatalf("the server must keep answering, got %s", body)
	}
}

func TestToolActivity_UnknownToolIsGeneric(t *testing.T) {
	sink := newFakeSink()
	ts := activityServer(t, sink, nil)
	logs := captureLogs(t)

	rpc(t, ts.URL, callTool("nope-SECRET-MARKER", `{}`))
	want := activity.Event{Attribution: testAttribution, Action: activity.Generic(activity.KindWrite), Outcome: activity.OutcomeRefused}
	if ev := sink.only(t); ev != want {
		t.Fatalf("got %+v, want %+v", ev, want)
	}
	if strings.Contains(logs.String(), "SECRET-MARKER") {
		t.Fatalf("the client's tool name reached the log: %s", logs.String())
	}
}

func TestToolActivity_ProtocolTrafficNotRecorded(t *testing.T) {
	sink := newFakeSink()
	ts := activityServer(t, sink, nil)
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"prompts/list","params":{}}`,
		`{"jsonrpc":"2.0","id":4,"method":"ping"}`,
	} {
		rpc(t, ts.URL, body)
	}
	if evs := sink.all(); len(evs) != 0 {
		t.Fatalf("protocol traffic is not activity, got %+v", evs)
	}
}

func TestToolActivity_RunTimeVerb(t *testing.T) {
	sink := newFakeSink()
	ts := activityServer(t, sink, nil)
	rpc(t, ts.URL, callTool("act_write", `{"mode":"unarchive"}`))
	if ev := sink.only(t); ev.Verb != activity.VerbUnarchived || ev.Subject != activity.SubjectCategory {
		t.Fatalf("the run-time verb must reach the event, got %+v", ev)
	}
}

func TestToolActivity_SchemaInvalidArgsRefused(t *testing.T) {
	sink := newFakeSink()
	ts := activityServer(t, sink, nil)
	_, out := rpc(t, ts.URL, callTool("act_write", `{"mode":42}`))
	if body := string(mustJSON(t, out)); !strings.Contains(body, `"isError":true`) {
		t.Fatalf("wrong argument types answer an isError result, got %s", body)
	}
	ev := sink.only(t)
	if ev.Outcome != activity.OutcomeRefused || ev.Action != (activity.Action{Subject: activity.SubjectCategory, Verb: activity.VerbArchived, Kind: activity.KindWrite}) {
		t.Fatalf("invalid arguments are refused under the tool's own action, got %+v", ev)
	}
}

// The SDK (v1.8.0, stateless JSON) neither cancels a tool's context nor
// returns from ServeHTTP when the client hangs up: it waits for the tool. What
// does end is the HTTP request's context, so the test waits for that before
// letting the tool finish: the event is recorded after the server saw the
// disconnect.
func TestToolActivity_ClientGoneMidCallStillRecorded(t *testing.T) {
	sink := newFakeSink()
	requests := make(chan context.Context, 1)
	inner := attributed(webmcp.NewHandler(webmcp.Compose(registerActivityTools), sink), nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Context()
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL, strings.NewReader(callTool("act_write", `{"mode":"block"}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	select {
	case <-toolStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the tool never started")
	}
	reqCtx := <-requests
	cancel()
	<-done
	select {
	case <-reqCtx.Done():
	case <-time.After(5 * time.Second):
		toolRelease <- struct{}{}
		t.Fatal("the server must see the client hang up")
	}
	if evs := sink.all(); len(evs) != 0 {
		t.Fatalf("nothing is recorded before the tool finishes, got %+v", evs)
	}
	toolRelease <- struct{}{}
	select {
	case <-sink.got:
	case <-time.After(5 * time.Second):
		t.Fatal("a call whose client hung up must still be recorded")
	}
	if ev := sink.only(t); ev.Outcome != activity.OutcomeOK {
		t.Fatalf("the tool finished, so the call is ok, got %+v", ev)
	}
}

func TestToolActivity_SessionNotRecorded(t *testing.T) {
	sink := newFakeSink()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, _ := activity.With(r.Context())
		webmcp.NewHandler(webmcp.Compose(registerActivityTools), sink).ServeHTTP(w, r.WithContext(ctx))
	}))
	t.Cleanup(ts.Close)
	rpc(t, ts.URL, callTool("act_write", `{"mode":"ok"}`))
	rpc(t, ts.URL, callTool("nope", `{}`))
	if evs := sink.all(); len(evs) != 0 {
		t.Fatalf("an unattributed request records nothing, got %+v", evs)
	}
}

func TestToolActivity_CeilingRefusesLaterCalls(t *testing.T) {
	sink := newFakeSink()
	reserves := 0
	ts := activityServer(t, sink, func() error {
		reserves++
		return errs.NewValidation("over")
	})
	batch := `[` + callTool("act_write", `{"mode":"ok"}`) + `,` +
		strings.Replace(callTool("act_write", `{"mode":"ok"}`), `"id":7`, `"id":8`, 1) + `]`
	_, raw := rpcRaw(t, ts.URL, batch)
	if !strings.Contains(raw, `Too many attempts. Try again later.`) || !strings.Contains(raw, `"ok":true`) {
		t.Fatalf("the first call runs, the second gets the frozen 429 text, got %s", raw)
	}
	if reserves != 1 {
		t.Fatalf("only calls after the first spend the ceiling, reserved %d times", reserves)
	}
	evs := sink.all()
	if len(evs) != 2 {
		t.Fatalf("each call of a batch is its own event, got %+v", evs)
	}
	var folded, ok int
	for _, ev := range evs {
		switch {
		case ev.Folded && ev.Action == activity.Generic(activity.KindWrite) && ev.Outcome == activity.OutcomeRefused && ev.ResourceType == "":
			folded++
		case !ev.Folded && ev.Verb == activity.VerbArchived && ev.Outcome == activity.OutcomeOK:
			ok++
		}
	}
	if folded != 1 || ok != 1 {
		t.Fatalf("want one ok call and one folded refusal, got %+v", evs)
	}
}

func rpcRaw(t *testing.T, url, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.String()
}

// captureLogs routes slog into a buffer without the time attribute, whose
// digits could match a searched-for marker.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &logs
}

func silenceLogs(t *testing.T) {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(prev) })
}

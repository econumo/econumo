package transaction_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	apptransaction "github.com/econumo/econumo/internal/transaction"
	"github.com/econumo/econumo/prompts"
)

type statementCompleter struct {
	calls  int
	system string
	parts  []ai.Part
	schema *ai.Schema
	opts   ai.CallOptions
	reply  ai.Reply
	err    error
}

func (c *statementCompleter) CompleteParts(_ context.Context, _, system string, parts []ai.Part, schema *ai.Schema, opts ai.CallOptions) (ai.Reply, error) {
	c.calls++
	c.system, c.parts, c.schema, c.opts = system, parts, schema, opts
	return c.reply, c.err
}

type countingLimiter struct {
	deny      bool
	reserved  int
	allowedOK int
}

func (l *countingLimiter) Allow(context.Context, string, string) error {
	if l.deny {
		return errs.NewTooManyRequestsRetryAfter("x", 7)
	}
	l.allowedOK++
	return nil
}

func (l *countingLimiter) Reserve(string, string) error { l.reserved++; return nil }

func statementService(c apptransaction.StatementCompleter, facts apptransaction.AIFactsInfo, limiter apptransaction.AttemptLimiter) *apptransaction.Service {
	svc := apptransaction.NewService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	if c != nil {
		svc.SetStatementReader(c, columnsFacts{info: facts}, limiter)
	}
	return svc
}

const oneRow = `{"date":"01.02.2026","description":"Coffee","amount":"-3.50","currency":"EUR"}`

func stopReply(content string) ai.Reply { return ai.Reply{Content: content, FinishReason: "stop"} }

func readStatement(svc *apptransaction.Service, data []byte) (*model.ReadStatementResult, error) {
	return svc.ReadStatement(context.Background(), columnsUser, model.ReadStatementRequest{Data: data})
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var ve *errs.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v (%T), want a validation error with code %s", err, err, code)
	}
	if ve.MsgCode == code {
		return
	}
	for _, f := range ve.Fields {
		if f.Code == code {
			return
		}
	}
	t.Fatalf("err = %+v, want code %s", ve, code)
}

func TestDetectStatementKind(t *testing.T) {
	cases := []struct {
		name       string
		data       []byte
		kind, mime string
		ok         bool
	}{
		{"pdf", []byte("%PDF-1.7\n..."), "pdf", "application/pdf", true},
		{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10}, "image", "image/jpeg", true},
		{"png", []byte("\x89PNG\r\n\x1a\n\x00\x00"), "image", "image/png", true},
		{"webp", []byte("RIFF\x24\x00\x00\x00WEBPVP8 "), "image", "image/webp", true},
		{"heic", []byte("\x00\x00\x00\x18ftypheic"), "", "", false},
		{"text", []byte("Date;Amount\n2026-01-01;5,00 €\n"), "text", "text/plain", true},
		{"zip", []byte("PK\x03\x04"), "", "", false},
		{"nul", []byte("abc\x00def"), "", "", false},
		{"invalid utf8", []byte{'a', 0xC3, 0x28}, "", "", false},
		{"empty", nil, "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, mime, ok := apptransaction.DetectStatementKind(tc.data)
			if kind != tc.kind || mime != tc.mime || ok != tc.ok {
				t.Fatalf("got (%q, %q, %v), want (%q, %q, %v)", kind, mime, ok, tc.kind, tc.mime, tc.ok)
			}
		})
	}
}

func TestReadStatement_SniffsNotTrusts(t *testing.T) {
	c := &statementCompleter{reply: stopReply(`{"rows":[` + oneRow + `]}`)}
	_, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("PK\x03\x04zip"))
	requireCode(t, err, errs.CodeTransactionStatementUnsupported)
	var ve *errs.ValidationError
	errors.As(err, &ve)
	if len(ve.Fields) != 1 || ve.Fields[0].Key != "file" {
		t.Fatalf("fields = %+v, want one on file", ve.Fields)
	}
	if c.calls != 0 {
		t.Fatalf("completer called %d times", c.calls)
	}
	_, err = readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), nil)
	requireCode(t, err, errs.CodeTransactionStatementUnsupported)
}

func TestReadStatement_OptedOutAfterConsent(t *testing.T) {
	for name, facts := range map[string]apptransaction.AIFactsInfo{
		"import files off": {ImportFilesOff: true},
		"ai off":           {AIOff: true},
		"readonly":         {Readonly: true},
	} {
		t.Run(name, func(t *testing.T) {
			c := &statementCompleter{reply: stopReply(`{"rows":[` + oneRow + `]}`)}
			_, err := readStatement(statementService(c, facts, nil), []byte("PK\x03\x04zip"))
			requireCode(t, err, errs.CodeTransactionStatementUnavailable)
			_, err = readStatement(statementService(c, facts, nil), []byte("a,b\n1,2\n"))
			requireCode(t, err, errs.CodeTransactionStatementUnavailable)
			if c.calls != 0 {
				t.Fatalf("completer called %d times", c.calls)
			}
		})
	}
	_, err := readStatement(statementService(nil, apptransaction.AIFactsInfo{}, nil), []byte("a,b\n"))
	requireCode(t, err, errs.CodeTransactionStatementUnavailable)
}

func TestReadStatement_PDFParts(t *testing.T) {
	c := &statementCompleter{reply: stopReply(`{"rows":[` + oneRow + `]}`)}
	data := []byte("%PDF-1.4 body")
	res, err := readStatement(statementService(c, apptransaction.AIFactsInfo{Language: "de"}, nil), data)
	if err != nil {
		t.Fatal(err)
	}
	if c.system != prompts.ReadStatement {
		t.Fatal("system prompt is not prompts.ReadStatement")
	}
	if len(c.parts) != 2 || c.parts[0].Text != `{"language":"de"}` {
		t.Fatalf("parts = %+v", c.parts)
	}
	want := ai.Part{FileName: "statement.pdf", FileData: "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(data)}
	if c.parts[1] != want {
		t.Fatalf("file part = %+v", c.parts[1])
	}
	if c.opts.PDFEngine != "native" || c.opts.MaxTokens != 8000 {
		t.Fatalf("opts = %+v", c.opts)
	}
	if c.schema == nil || c.schema.Name != "statement_rows" {
		t.Fatalf("schema = %+v", c.schema)
	}
	if res.Complete != 1 || len(res.Rows) != 1 {
		t.Fatalf("res = %+v", res)
	}
}

func TestReadStatement_ImageAndText(t *testing.T) {
	c := &statementCompleter{reply: stopReply(`{"rows":[` + oneRow + `]}`)}
	svc := statementService(c, apptransaction.AIFactsInfo{}, nil)
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00")
	if _, err := readStatement(svc, png); err != nil {
		t.Fatal(err)
	}
	if len(c.parts) != 2 || c.parts[0].Text != `{"language":"en"}` {
		t.Fatalf("parts = %+v", c.parts)
	}
	if want := (ai.Part{ImageURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}); c.parts[1] != want {
		t.Fatalf("image part = %+v", c.parts[1])
	}
	if c.opts.PDFEngine != "" || c.opts.MaxTokens != 8000 || c.system != prompts.ReadStatement {
		t.Fatalf("opts = %+v", c.opts)
	}
	if _, err := readStatement(svc, []byte("Date;Amount\n1;2\n")); err != nil {
		t.Fatal(err)
	}
	if want := (ai.Part{Text: "Date;Amount\n1;2\n"}); c.parts[1] != want {
		t.Fatalf("text part = %+v", c.parts[1])
	}
	if c.opts.PDFEngine != "" {
		t.Fatalf("opts = %+v", c.opts)
	}
}

func TestReadStatement_Rows(t *testing.T) {
	c := &statementCompleter{reply: stopReply(`{"rows":[
		{"date":"1 Feb","description":"A","amount":"-1","currency":"eur"},
		{"date":" ","description":"","amount":"  ","currency":"USD"},
		{"date":"2 Feb","description":"B","amount":"2","currency":"EUR"}]}`)}
	res, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 || res.Rows[0] != [3]string{"1 Feb", "A", "-1"} || res.Rows[1] != [3]string{"2 Feb", "B", "2"} {
		t.Fatalf("rows = %+v", res.Rows)
	}
	if res.Complete != 1 || res.Currency == nil || *res.Currency != "EUR" {
		t.Fatalf("res = %+v", res)
	}
}

func TestReadStatement_NoValidCurrency(t *testing.T) {
	c := &statementCompleter{reply: stopReply(`{"rows":[{"date":"d","description":"x","amount":"1","currency":"euro"},{"date":"d","description":"y","amount":"1","currency":null}]}`)}
	res, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Currency != nil {
		t.Fatalf("currency = %q, want nil", *res.Currency)
	}
}

func TestReadStatement_Truncated(t *testing.T) {
	c := &statementCompleter{reply: ai.Reply{Content: `{"rows":[` + oneRow + `,{"date":"02.02.2026","descr`, FinishReason: "length"}}
	res, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || res.Complete != 0 {
		t.Fatalf("res = %+v", res)
	}
	c.reply = ai.Reply{Content: `{"rows":[` + oneRow + `,` + oneRow, FinishReason: "length"}
	res, err = readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	if err != nil || len(res.Rows) != 2 || res.Complete != 0 {
		t.Fatalf("closed rows cut before ]: res = %+v, err = %v", res, err)
	}
}

func TestRecoverRows_Truncated(t *testing.T) {
	c := &statementCompleter{reply: ai.Reply{Content: "```json\n{\"rows\":[" + oneRow + `,{"date":"x","description":"Tr`, FinishReason: "length"}}
	res, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	if err != nil || len(res.Rows) != 1 || res.Complete != 0 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	c.reply = ai.Reply{Content: `{"rows":[` + oneRow + `,{"date":1,"description":"a","amount":"1","currency":null},{"date":"x","descr`, FinishReason: "length"}
	_, err = readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	requireCode(t, err, errs.CodeTransactionStatementUnreadable)
	c.reply = ai.Reply{Content: `{"rows":[{"date":"x","descr`, FinishReason: "length"}
	_, err = readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	requireCode(t, err, errs.CodeTransactionStatementUnreadable)
}

func TestRecoverRows_SyntaxErrorMidArray(t *testing.T) {
	c := &statementCompleter{reply: ai.Reply{Content: `{"rows":[` + oneRow + `,{"date":"x" "amount":"1"},` + oneRow, FinishReason: "length"}}
	_, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	requireCode(t, err, errs.CodeTransactionStatementUnreadable)
	// the array closed by a '}' loses every row after it: not a cut
	c.reply = ai.Reply{Content: `{"rows":[` + oneRow + `}, ` + oneRow + `]}`, FinishReason: "length"}
	_, err = readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	requireCode(t, err, errs.CodeTransactionStatementUnreadable)
}

func TestRecoverRows_ClosedInvalidFinalRow(t *testing.T) {
	c := &statementCompleter{reply: ai.Reply{Content: `{"rows":[` + oneRow + `,{"date":"x","description":"a","amount":"1",}`, FinishReason: "length"}}
	_, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	requireCode(t, err, errs.CodeTransactionStatementUnreadable)
}

type failingFacts struct{}

func (failingFacts) AIFacts(context.Context, vo.Id) (apptransaction.AIFactsInfo, error) {
	return apptransaction.AIFactsInfo{}, errors.New("FACTSMARKER")
}

func TestStatement_FactsError(t *testing.T) {
	c := &statementCompleter{reply: stopReply(`{"rows":[` + oneRow + `]}`)}
	limiter := &countingLimiter{}
	svc := apptransaction.NewService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	svc.SetStatementReader(c, failingFacts{}, limiter)
	_, err := readStatement(svc, []byte("text"))
	requireCode(t, err, errs.CodeTransactionStatementUnreadable)
	err = svc.CheckStatementAccess(context.Background(), columnsUser)
	requireCode(t, err, errs.CodeTransactionStatementUnreadable)
	if c.calls != 0 || limiter.reserved != 0 || limiter.allowedOK != 0 {
		t.Fatalf("calls=%d limiter=%+v", c.calls, limiter)
	}
}

func TestReadStatement_BadFinishReason(t *testing.T) {
	for _, reason := range []string{"content_filter", "error", ""} {
		c := &statementCompleter{reply: ai.Reply{Content: `{"rows":[` + oneRow + `]}`, FinishReason: reason}}
		_, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
		requireCode(t, err, errs.CodeTransactionStatementUnreadable)
	}
}

func TestReadStatement_SchemaOffShapes(t *testing.T) {
	svc := func(content string) error {
		c := &statementCompleter{reply: stopReply(content)}
		_, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
		return err
	}
	requireCode(t, svc(`{"rows":[`+oneRow+`,{"date":"d","description":"x","currency":"EUR"}]}`), errs.CodeTransactionStatementUnreadable)
	requireCode(t, svc(`{"rows":[`+oneRow+`,{"date":"d","description":"x","amount":12,"currency":"EUR"}]}`), errs.CodeTransactionStatementUnreadable)
	requireCode(t, svc(`{"rows":[`+oneRow+`,{"date":"d","description":"x","amount":null,"currency":"EUR"}]}`), errs.CodeTransactionStatementUnreadable)
	requireCode(t, svc(`{"rows":[`+oneRow+`,{"date":"d","description":"x","amount":"1","currency":5}]}`), errs.CodeTransactionStatementUnreadable)
	requireCode(t, svc(`{"rows":[`+oneRow+`,"nope"]}`), errs.CodeTransactionStatementUnreadable)

	c := &statementCompleter{reply: stopReply(`{"rows":[{"date":"31.02.2026","description":"x","amount":"1","currency":null}]}`)}
	res, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows[0][0] != "31.02.2026" || res.Currency != nil {
		t.Fatalf("res = %+v", res)
	}
}

func TestCheckStatementAccess(t *testing.T) {
	ctx := context.Background()
	if err := statementService(nil, apptransaction.AIFactsInfo{}, nil).CheckStatementAccess(ctx, columnsUser); err == nil {
		t.Fatal("nil reader allowed")
	} else {
		requireCode(t, err, errs.CodeTransactionStatementUnavailable)
	}
	for _, facts := range []apptransaction.AIFactsInfo{{AIOff: true}, {Readonly: true}, {ImportFilesOff: true}} {
		limiter := &countingLimiter{}
		err := statementService(&statementCompleter{}, facts, limiter).CheckStatementAccess(ctx, columnsUser)
		requireCode(t, err, errs.CodeTransactionStatementUnavailable)
		if limiter.reserved != 0 {
			t.Fatal("opted-out caller reserved a slot")
		}
	}
	err := statementService(&statementCompleter{}, apptransaction.AIFactsInfo{}, &countingLimiter{deny: true}).CheckStatementAccess(ctx, columnsUser)
	var tooMany *errs.TooManyRequestsError
	if !errors.As(err, &tooMany) || tooMany.RetryAfter != 7 {
		t.Fatalf("err = %#v, want the limiter's own too many requests", err)
	}
	limiter := &countingLimiter{}
	if err := statementService(&statementCompleter{}, apptransaction.AIFactsInfo{}, limiter).CheckStatementAccess(ctx, columnsUser); err != nil {
		t.Fatal(err)
	}
	if limiter.reserved != 1 {
		t.Fatalf("reserved = %d, want 1: the gate takes the slot", limiter.reserved)
	}
}

func TestReadStatement_TheGateTakesTheOnlySlot(t *testing.T) {
	ctx := context.Background()
	limiter := &countingLimiter{}
	c := &statementCompleter{reply: stopReply(`{"rows":[` + oneRow + `]}`)}
	svc := statementService(c, apptransaction.AIFactsInfo{}, limiter)
	if err := svc.CheckStatementAccess(ctx, columnsUser); err != nil {
		t.Fatal(err)
	}
	if _, err := readStatement(svc, []byte("text")); err != nil {
		t.Fatal(err)
	}
	if limiter.reserved != 1 {
		t.Fatalf("reserved = %d, want 1 per request", limiter.reserved)
	}
	// an upload that turns out unsupported has used its slot all the same
	limiter = &countingLimiter{}
	svc = statementService(c, apptransaction.AIFactsInfo{}, limiter)
	if err := svc.CheckStatementAccess(ctx, columnsUser); err != nil {
		t.Fatal(err)
	}
	_, err := readStatement(svc, []byte("PK\x03\x04zip"))
	requireCode(t, err, errs.CodeTransactionStatementUnsupported)
	if limiter.reserved != 1 {
		t.Fatalf("unsupported upload: reserved %d, want 1", limiter.reserved)
	}
}

func TestCheckStatementAccess_ABurstCannotPassTheLimit(t *testing.T) {
	limiter := ratelimit.New(ratelimit.Config{Limits: map[string]int{apptransaction.RateScopeImportStatement: 3}}, statementClock{})
	svc := statementService(&statementCompleter{}, apptransaction.AIFactsInfo{}, limiter)
	var passed atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if svc.CheckStatementAccess(context.Background(), columnsUser) == nil {
				passed.Add(1)
			}
		})
	}
	wg.Wait()
	if passed.Load() != 3 {
		t.Fatalf("%d simultaneous requests passed the gate, want the limit of 3", passed.Load())
	}
}

type statementClock struct{}

func (statementClock) Now() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) }

func TestReadStatement_NoRows(t *testing.T) {
	for name, c := range map[string]*statementCompleter{
		"empty rows": {reply: stopReply(`{"rows":[]}`)},
		"all blank":  {reply: stopReply(`{"rows":[{"date":"","description":" ","amount":"","currency":null}]}`)},
		"provider":   {err: errors.New("boom")},
		"malformed":  {reply: stopReply(`{"rows":[{"date":`)},
		"no json":    {reply: stopReply(`sorry`)},
		"empty":      {reply: stopReply(``)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), []byte("text"))
			requireCode(t, err, errs.CodeTransactionStatementUnreadable)
		})
	}
}

func TestReadStatement_NoContentInErrorsOrLogs(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	data := []byte("FILEMARKER statement")
	cases := map[string]*statementCompleter{
		"provider error": {err: errors.New("ERRMARKER FILEMARKER")},
		"bad cell":       {reply: stopReply(`{"rows":[{"date":"d","description":"CELLMARKER","amount":12,"currency":null}]}`)},
		"bad finish":     {reply: ai.Reply{Content: `{"rows":[{"date":"d","description":"CELLMARKER","amount":"1","currency":null}]}`, FinishReason: "error"}},
		"ok":             {reply: stopReply(`{"rows":[{"date":"d","description":"CELLMARKER","amount":"1","currency":null}]}`)},
	}
	for name, c := range cases {
		res, err := readStatement(statementService(c, apptransaction.AIFactsInfo{}, nil), data)
		if err != nil && (strings.Contains(err.Error(), "MARKER")) {
			t.Fatalf("%s: error carries content: %v", name, err)
		}
		if name != "ok" && res != nil {
			t.Fatalf("%s: unexpected result", name)
		}
	}
	if out := buf.String(); strings.Contains(out, "MARKER") {
		t.Fatalf("log carries content: %s", out)
	}
	if !strings.Contains(buf.String(), "statement reading failed") {
		t.Fatalf("no failure warning logged: %q", buf.String())
	}
}

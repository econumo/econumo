package api_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/shared/vo"
	apptransaction "github.com/econumo/econumo/internal/transaction"
	handlertransaction "github.com/econumo/econumo/internal/transaction/api"
)

type slowStatementReader struct {
	delay time.Duration
	calls atomic.Int32
}

func (s *slowStatementReader) CompleteParts(ctx context.Context, _, _ string, _ []ai.Part, _ *ai.Schema, _ ai.CallOptions) (ai.Reply, error) {
	s.calls.Add(1)
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return ai.Reply{}, ctx.Err()
	}
	return ai.Reply{Content: `{"rows":[{"date":"01.02.2026","description":"Coffee","amount":"-3.50","currency":"USD"}]}`, FinishReason: "stop"}, nil
}

type openFacts struct{}

func (openFacts) AIFacts(context.Context, vo.Id) (apptransaction.AIFactsInfo, error) {
	return apptransaction.AIFactsInfo{}, nil
}

func postStatementForm(t *testing.T, h *harness, fill func(*multipart.Writer)) (int, envelope) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	fill(w)
	w.Close()
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/api/v1/transaction/read-statement", &body)
	req.Header.Set("Authorization", "Bearer "+h.token(t))
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := new(bytes.Buffer)
	buf.ReadFrom(resp.Body)
	var env envelope
	env.raw = buf.Bytes()
	return resp.StatusCode, env
}

func addStatementFile(t *testing.T, w *multipart.Writer) {
	t.Helper()
	fw, err := w.CreateFormFile("file", "march.txt")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte("Date;Amount\n01.02.2026;-3.50\n"))
}

func TestReadStatement_ReadDeadlineDoesNotCutTheProviderCall(t *testing.T) {
	restore := handlertransaction.SetReadStatementWindows(150*time.Millisecond, 10*time.Second)
	defer restore()
	h := newHarness(t)
	reader := &slowStatementReader{delay: 700 * time.Millisecond}
	h.svc.SetStatementReader(reader, openFacts{}, nil)

	status, env := postStatementForm(t, h, func(w *multipart.Writer) { addStatementFile(t, w) })
	if status != http.StatusOK || !strings.Contains(string(env.raw), `"Coffee"`) {
		t.Fatalf("status %d: %s", status, env.raw)
	}
}

func TestReadStatement_TrailingPartOverTheCapIsRefused(t *testing.T) {
	h := newHarness(t)
	reader := &slowStatementReader{}
	h.svc.SetStatementReader(reader, openFacts{}, nil)

	status, env := postStatementForm(t, h, func(w *multipart.Writer) {
		addStatementFile(t, w)
		w.WriteField("pad", strings.Repeat("a", 12<<20))
	})
	if status != http.StatusBadRequest || reader.calls.Load() != 0 {
		t.Fatalf("status %d calls %d: %s", status, reader.calls.Load(), env.raw)
	}
}
